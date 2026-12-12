import { Bot, Cable, ScrollText } from 'lucide-react'
import { api } from '../lib/api'
import { useQuery } from '../lib/query'
import { useTabParam } from '../lib/useTabParam'
import Page from '../components/Layout/Page'
import PageHeader from '../components/ui/PageHeader'
import Tabs from '../components/ui/Tabs'
import ConnectionsTab from '../components/fleet/ConnectionsTab'
import AgentsTab from '../components/fleet/AgentsTab'
import SourcesTab from '../components/fleet/SourcesTab'

const TABS = ['connections', 'agents', 'sources'] as const
type FleetTab = (typeof TABS)[number]

/** /fleet: where Avalok reads logs from. Tabs live in ?tab= so search can deep-link to them. */
export default function FleetPage() {
  const [tab, setTab] = useTabParam(TABS)
  // `limit: 1` requests only for the totals shown on the tabs.
  const connections = useQuery(['connections', 'count'], () => api.listConnections({ limit: 1 }))
  const agents = useQuery(['agents', 'count'], () => api.listAgents({ limit: 1 }))
  const sources = useQuery(['sources', 'count'], () => api.listSources({ limit: 1 }))

  return (
    <Page>
      <PageHeader
        eyebrow="Fleet"
        title="Fleet"
        description="Where Avalok reads logs from: cloud and cluster connections, VM agents, and the individual log sources they provide."
        tabs={
          <Tabs
            active={tab}
            onChange={id => setTab(id as FleetTab)}
            tabs={[
              { id: 'connections', label: 'Connections', icon: Cable, count: connections.data?.total },
              { id: 'agents', label: 'Agents', icon: Bot, count: agents.data?.total },
              { id: 'sources', label: 'Sources', icon: ScrollText, count: sources.data?.total },
            ]}
          />
        }
      />
      <div role="tabpanel" aria-label={tab} className="animate-fade-up">
        {tab === 'connections' && <ConnectionsTab />}
        {tab === 'agents' && <AgentsTab />}
        {tab === 'sources' && <SourcesTab />}
      </div>
    </Page>
  )
}
