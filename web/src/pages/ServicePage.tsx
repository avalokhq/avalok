import { Link, useParams } from 'react-router-dom'
import { FolderOpen, Info, Layers, Radio } from 'lucide-react'
import Page from '../components/Layout/Page'
import PageHeader from '../components/ui/PageHeader'
import Tabs from '../components/ui/Tabs'
import ButtonLink from '../components/ui/ButtonLink'
import HealthBadge from '../components/ui/HealthBadge'
import LabelList from '../components/ui/LabelList'
import Skeleton from '../components/ui/Skeleton'
import { ErrorAlert } from '../components/forms/QueryState'
import SourcesTab from '../components/service/SourcesTab'
import AboutTab from '../components/service/AboutTab'
import ForbiddenPage from './ForbiddenPage'
import NotFoundPage from './NotFoundPage'
import { api, ApiError } from '../lib/api'
import { useInfiniteList, useQuery } from '../lib/query'
import { useTabParam } from '../lib/useTabParam'
import { isBrowsable } from '../lib/providers'
import { roleAtLeast } from '../lib/session'

const TABS = ['sources', 'about'] as const

/** One service: its sources (tail, browse, check) and details. */
export default function ServicePage() {
  const { id = '' } = useParams()
  const [tab, setTab] = useTabParam(TABS)
  const svc = useQuery(['service', id], () => api.getService(id))
  const sources = useInfiniteList(['sources', { service_id: id }], cursor => api.listSources({ service_id: id, limit: 200, cursor }))

  if (svc.error instanceof ApiError && svc.error.status === 404) return <NotFoundPage />
  if (svc.error instanceof ApiError && svc.error.status === 403) return <ForbiddenPage reason="source" />

  const s = svc.data
  const readable = sources.items.filter(x => roleAtLeast(x.access, 'viewer'))
  const firstBrowsable = readable.find(x => isBrowsable(x.kind))

  return (
    <Page>
      {svc.error != null && !s && <ErrorAlert error={svc.error} onRetry={svc.refetch} title="Couldn't load this service" />}
      {!s && svc.loading && (
        <div className="mb-8 space-y-3">
          <Skeleton.Line width="w-24" />
          <Skeleton className="h-8 w-72 !rounded-control" />
          <Skeleton.Line width="w-96" />
        </div>
      )}
      {s && (
        <PageHeader
          eyebrow={<Link to="/" className="hover:underline">Catalog</Link>}
          title={
            <span className="flex flex-wrap items-center gap-3">
              {s.display_name || s.name}
              <HealthBadge status={s.status} />
            </span>
          }
          description={s.description}
          className="!mb-4"
          actions={
            <>
              {firstBrowsable && (
                <ButtonLink to={`/files?source=${encodeURIComponent(firstBrowsable.id)}`} leftIcon={<FolderOpen />}>
                  Browse files
                </ButtonLink>
              )}
              <ButtonLink
                to={`/tail?service=${encodeURIComponent(s.id)}`}
                variant="primary"
                leftIcon={<Radio />}
                disabled={s.source_count === 0}
              >
                Tail all sources
              </ButtonLink>
            </>
          }
        />
      )}
      {s && Object.keys(s.labels).length > 0 && <LabelList labels={s.labels} className="mb-6" />}
      {s && (
        <Tabs
          className="mb-6"
          active={tab}
          onChange={id => setTab(id as (typeof TABS)[number])}
          tabs={[
            { id: 'sources', label: 'Sources', icon: Layers, count: sources.loading ? undefined : sources.total },
            { id: 'about', label: 'Labels & about', icon: Info },
          ]}
        />
      )}
      {s && tab === 'sources' && <SourcesTab service={s} list={sources} />}
      {s && tab === 'about' && <AboutTab service={s} />}
    </Page>
  )
}

