import { Activity, KeyRound, ScrollText, Settings, Users, UsersRound } from 'lucide-react'
import { useTabParam } from '../lib/useTabParam'
import Page from '../components/Layout/Page'
import PageHeader from '../components/ui/PageHeader'
import Tabs from '../components/ui/Tabs'
import { ADMIN_TABS, type AdminTab } from '../components/admin/adminHelpers'
import AuditTab from '../components/admin/AuditTab'
import DiagnosticsTab from '../components/admin/DiagnosticsTab'
import SettingsTab from '../components/admin/SettingsTab'
import SsoTab from '../components/admin/SsoTab'
import TeamsTab from '../components/admin/TeamsTab'
import UsersTab from '../components/admin/UsersTab'

const TAB_ITEMS: { id: AdminTab; label: string; icon: React.FC<{ className?: string }> }[] = [
  { id: 'users', label: 'Users', icon: Users },
  { id: 'teams', label: 'Teams & access', icon: UsersRound },
  { id: 'sso', label: 'Single sign-on', icon: KeyRound },
  { id: 'audit', label: 'Audit log', icon: ScrollText },
  { id: 'settings', label: 'Settings', icon: Settings },
  { id: 'diagnostics', label: 'Diagnostics', icon: Activity },
]

/** /admin: people, access, sign-in, audit and server health. Tabs live in ?tab= so search can deep-link to them. */
export default function AdminPage() {
  const [tab, setTab] = useTabParam(ADMIN_TABS)
  const label = TAB_ITEMS.find(t => t.id === tab)?.label ?? tab

  return (
    <Page>
      <PageHeader
        eyebrow="Administration"
        title="Admin"
        description="Who can sign in, what each team can see, how people sign in, what happened, and how the server is doing."
        tabs={<Tabs active={tab} onChange={id => setTab(id as AdminTab)} tabs={TAB_ITEMS} />}
      />
      <div role="tabpanel" aria-label={label} className="animate-fade-up" key={tab}>
        {tab === 'users' && <UsersTab onNavigate={setTab} />}
        {tab === 'teams' && <TeamsTab />}
        {tab === 'sso' && <SsoTab />}
        {tab === 'audit' && <AuditTab />}
        {tab === 'settings' && <SettingsTab onNavigate={setTab} />}
        {tab === 'diagnostics' && <DiagnosticsTab />}
      </div>
    </Page>
  )
}
