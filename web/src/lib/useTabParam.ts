import { useCallback } from 'react'
import { useSearchParams } from 'react-router-dom'

/**
 * Keeps the active tab in `?tab=` so every tab is deep-linkable (search, docs, support links).
 * Unknown values fall back to the first tab.
 */
export function useTabParam<T extends string>(tabs: readonly T[], param = 'tab'): [T, (t: T) => void] {
  const [params, setParams] = useSearchParams()
  const raw = params.get(param) as T | null
  const active = raw && tabs.includes(raw) ? raw : tabs[0]
  const set = useCallback((t: T) => {
    // Tab-scoped params (filters, selection) don't carry over to another tab.
    setParams(new URLSearchParams({ [param]: t }))
  }, [param, setParams])
  return [active, set]
}
