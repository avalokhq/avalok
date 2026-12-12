import { CopyField } from '../ui/CopyButton'
import { ssoUrls } from './adminHelpers'

interface Props {
  id: string
  kind: 'oidc' | 'saml'
  /** Custom SP entity ID (SAML); blank means the SP metadata URL. */
  entityId?: string
}

/** Copyable values to register in the IdP. Built from this page's origin, which must be the public URL. */
export default function IdpSetupValues({ id, kind, entityId }: Props) {
  const u = ssoUrls(id)
  return (
    <div className="flex flex-col gap-3">
      {kind === 'oidc' ? (
        <CopyField label="Redirect URI" value={u.redirect} />
      ) : (
        <>
          <CopyField label="Identifier (Entity ID)" value={entityId || u.metadata} />
          <CopyField label="Reply URL (ACS URL)" value={u.acs} />
          {entityId && <CopyField label="SP metadata URL" value={u.metadata} />}
        </>
      )}
      <p className="text-xs text-fg-muted">
        Built from <code className="font-mono">{window.location.origin}</code>. This must be the address people use to reach Avalok
        (<code className="font-mono">AVALOK_PUBLIC_URL</code>); if you're on a different address, replace it before pasting.
      </p>
    </div>
  )
}
