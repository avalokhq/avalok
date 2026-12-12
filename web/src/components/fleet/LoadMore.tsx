import { useEffect, useRef } from 'react'
import { formatCount } from '../../lib/format'
import Button from '../ui/Button'

interface LoadMoreProps {
  shown: number
  total: number
  hasMore: boolean
  loading: boolean
  onLoadMore: () => void
  noun: string
}

/** "Showing N of M" + Load more button; also loads the next page when scrolled into view. */
export default function LoadMore({ shown, total, hasMore, loading, onLoadMore, noun }: LoadMoreProps) {
  const ref = useRef<HTMLDivElement>(null)
  const loadRef = useRef(onLoadMore)
  useEffect(() => { loadRef.current = onLoadMore })

  useEffect(() => {
    const el = ref.current
    if (!el || !hasMore || typeof IntersectionObserver === 'undefined') return
    const io = new IntersectionObserver(entries => {
      if (entries.some(e => e.isIntersecting)) loadRef.current()
    }, { rootMargin: '400px 0px' })
    io.observe(el)
    return () => io.disconnect()
  }, [hasMore])

  if (shown === 0) return null
  return (
    <div ref={ref} className="flex items-center justify-between gap-3 px-1 text-xs text-fg-muted">
      <span className="tabular-nums" aria-live="polite">
        Showing {formatCount(shown)} of {formatCount(Math.max(total, shown))} {noun}
      </span>
      {hasMore && (
        <Button variant="secondary" size="sm" loading={loading} onClick={onLoadMore}>Load more</Button>
      )}
    </div>
  )
}
