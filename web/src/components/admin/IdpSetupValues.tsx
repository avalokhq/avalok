import { CopyField } from '../ui/CopyButton'
import { ssoUrls } from './adminHelpers'

/** Copyable values to register in the IdP. Built from this page's origin, which must be the public URL. */
export default function IdpSetupValues({ id, kind }: { id: string; kind: 'oidc' | 'saml' }) {
  const u = ssoUrls(id)
  return (
    <div className="flex flex-col gap-3">
      {kind === 'oidc' ? (
        <CopyField label="Redirect URI" value={u.redirect} />
      ) : (
        <>
          <CopyField label="ACS URL (reply URL)" value={u.acs} />
          <CopyField label="Entity ID / SP metadata URL" value={u.metadata} />
        </>
      )}
      <p className="text-xs text-fg-muted">
        Built from <code className="font-mono">{window.location.origin}</code>. This must be the address people use to reach Avalok
        (<code className="font-mono">AVALOK_PUBLIC_URL</code>); if you're on a different address, replace it before pasting.
      </p>
    </div>
  )
}
