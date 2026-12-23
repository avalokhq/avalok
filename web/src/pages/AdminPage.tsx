import { Activity, KeyRound, ScrollText, Settings, ShieldCheck, Users, UsersRound } from 'lucide-react'
import { useSearchParams } from 'react-router-dom'
import { useTabParam } from '../lib/useTabParam'
import { useCapabilities } from '../lib/session'
import { GLOBAL_ROLE_LABEL } from '../lib/roles'
import type { Permission } from '../lib/types'
import Alert from '../components/ui/Alert'
import Page from '../components/Layout/Page'
import PageHeader from '../components/ui/PageHeader'
import Tabs from '../components/ui/Tabs'
import { ADMIN_TABS, type AdminTab } from '../components/admin/adminHelpers'
import AccessTab from '../components/admin/AccessTab'
import AuditTab from '../components/admin/AuditTab'
import DiagnosticsTab from '../components/admin/DiagnosticsTab'
import SettingsTab from '../components/admin/SettingsTab'
import SsoTab from '../components/admin/SsoTab'
import TeamsTab from '../components/admin/TeamsTab'
import UsersTab from '../components/admin/UsersTab'

const TAB_ITEMS: { id: AdminTab; label: string; icon: React.FC<{ className?: string }>; need: Permission }[] = [
  { id: 'users', label: 'Users', icon: Users, need: 'users.read' },
  { id: 'teams', label: 'Teams', icon: UsersRound, need: 'teams.read' },
  { id: 'access', label: 'Access', icon: ShieldCheck, need: 'access.read' },
  { id: 'sso', label: 'Single sign-on', icon: KeyRound, need: 'sso.read' },
  { id: 'audit', label: 'Audit log', icon: ScrollText, need: 'audit.read' },
  { id: 'settings', label: 'Settings', icon: Settings, need: 'settings.read' },
  { id: 'diagnostics', label: 'Diagnostics', icon: Activity, need: 'diagnostics.read' },
]

/** /admin: people, access, sign-in, audit and server health. Tabs live in ?tab= so search can deep-link to them. */
export default function AdminPage() {
  const caps = useCapabilities()
  const items = TAB_ITEMS.filter(t => caps.can(t.need))
  const allowedTabs = ADMIN_TABS.filter(id => items.some(t => t.id === id))
  const [tab, setTab] = useTabParam(allowedTabs.length ? allowedTabs : ADMIN_TABS)
  // A sign-in filter link (search, lockout warnings) remounts the users list with that filter.
  const [params] = useSearchParams()
  const label = TAB_ITEMS.find(t => t.id === tab)?.label ?? tab

  return (
    <Page>
      <PageHeader
        eyebrow="Administration"
        title="Admin"
        description="Who can sign in, who can see which products, how people sign in, what happened, and how the server is doing."
        tabs={<Tabs active={tab} onChange={id => setTab(id as AdminTab)} tabs={items.map(({ need: _need, ...t }) => t)} />}
      />
      {!caps.admin && (
        <Alert tone="info" title={`Read-only for ${GLOBAL_ROLE_LABEL[caps.role]}s`} className="mb-6">
          You can look at everything here; only administrators can change it.
        </Alert>
      )}
      <div role="tabpanel" aria-label={label} className="animate-fade-up" key={tab}>
        {tab === 'users' && <UsersTab key={params.get('kind') ?? ''} onNavigate={setTab} />}
        {tab === 'teams' && <TeamsTab />}
        {tab === 'access' && <AccessTab />}
        {tab === 'sso' && <SsoTab />}
        {tab === 'audit' && <AuditTab />}
        {tab === 'settings' && <SettingsTab onNavigate={setTab} />}
        {tab === 'diagnostics' && <DiagnosticsTab />}
      </div>
    </Page>
  )
}
