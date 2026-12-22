import type { UserKindFilter } from '../../lib/types'

/**
 * Confirm-dialog text for turning a sign-in method off: how many people lose their only way in,
 * with a link to the matching (filtered) user list. A plain link because the dialog renders
 * outside the router.
 */
export function LockoutDescription({ count, kind, lead, fix }: { count: number; kind: UserKindFilter; lead: string; fix: string }) {
  return (
    <span className="flex flex-col gap-2">
      <span>{lead}</span>
      <span>
        <span className="font-medium text-fg">{count === 1 ? '1 person' : `${count} people`}</span> can't sign in any other way and will be locked out.{' '}
        <a href={`/admin?tab=users&kind=${kind}`} target="_blank" rel="noreferrer" className="rounded-control text-accent underline-offset-2 hover:underline">
          See who
        </a>
      </span>
      <span className="text-fg-muted">{fix}</span>
    </span>
  )
}
