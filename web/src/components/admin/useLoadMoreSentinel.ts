import { useEffect, useRef } from 'react'

/**
 * Infinite scroll: returns a ref for an element placed after the last row. When it scrolls
 * into view (and `enabled`), `onVisible` runs. Pass `resetKey` (e.g. the item count) so it fires
 * again when the sentinel is still visible after a page loads. Keep a "Load more" button as fallback.
 */
export function useLoadMoreSentinel<T extends Element>(onVisible: () => void, enabled: boolean, resetKey?: unknown) {
  const ref = useRef<T>(null)
  const cb = useRef(onVisible)
  useEffect(() => { cb.current = onVisible })

  useEffect(() => {
    const el = ref.current
    if (!el || !enabled || typeof IntersectionObserver === 'undefined') return
    const io = new IntersectionObserver(entries => {
      if (entries.some(e => e.isIntersecting)) cb.current()
    }, { rootMargin: '200px' })
    io.observe(el)
    return () => io.disconnect()
  }, [enabled, resetKey])

  return ref
}
