import { Compass } from 'lucide-react'
import Page from '../components/Layout/Page'
import EmptyState from '../components/ui/EmptyState'
import ButtonLink from '../components/ui/ButtonLink'

export default function NotFoundPage() {
  return (
    <Page>
      <EmptyState
        icon={<Compass />}
        title="Page not found"
        description="The link may be out of date, or the page was moved. Try the catalog or press Ctrl K to search."
        action={<ButtonLink to="/">Go to catalog</ButtonLink>}
      />
    </Page>
  )
}
