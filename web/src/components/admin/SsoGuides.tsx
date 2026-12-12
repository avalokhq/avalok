import { BookOpen } from 'lucide-react'
import Alert from '../ui/Alert'
import type { SsoUrls } from './adminHelpers'
import Disclosure from './Disclosure'
import { oidcGuides, samlGuides } from './guideData'

/** Renders `code` and **bold** inline markup used by the guide steps. */
function Rich({ text }: { text: string }) {
  const parts = text.split(/(`[^`]+`|\*\*[^*]+\*\*)/g).filter(Boolean)
  return (
    <>
      {parts.map((p, i) =>
        p.startsWith('`') ? (
          <code key={i} className="break-all rounded-control bg-surface-sunken px-1 py-0.5 font-mono text-xs text-fg">{p.slice(1, -1)}</code>
        ) : p.startsWith('**') ? (
          <span key={i} className="font-medium text-fg">{p.slice(2, -2)}</span>
        ) : (
          <span key={i}>{p}</span>
        ),
      )}
    </>
  )
}

/** Expandable step-by-step setup for Entra ID, Okta, Google Workspace and Keycloak. */
export default function SsoGuides({ kind, urls }: { kind: 'oidc' | 'saml'; urls: SsoUrls }) {
  const guides = kind === 'oidc' ? oidcGuides(urls) : samlGuides(urls)
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center gap-2 text-xs font-medium text-fg-secondary">
        <BookOpen aria-hidden className="size-3.5" />
        Setup guides
      </div>
      {guides.map(g => (
        <Disclosure key={g.id} title={g.name} meta={kind.toUpperCase()}>
          {g.note && <Alert tone="warning" className="mb-3">{g.note}</Alert>}
          <ol className="flex list-decimal flex-col gap-2 pl-5 text-sm text-fg-secondary marker:text-fg-muted">
            {g.steps.map((s, i) => <li key={i}><Rich text={s} /></li>)}
          </ol>
          {g.avalok && (
            <div className="mt-3 rounded-control border border-line bg-surface-sunken px-3 py-2">
              <div className="mb-1 text-xs font-medium text-fg-secondary">Then fill in here</div>
              <dl className="grid grid-cols-[8rem_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs">
                {g.avalok.map(([k, v]) => (
                  <div key={k} className="contents">
                    <dt className="text-fg-muted">{k}</dt>
                    <dd className="break-all font-mono text-fg">{v}</dd>
                  </div>
                ))}
              </dl>
            </div>
          )}
        </Disclosure>
      ))}
    </div>
  )
}
