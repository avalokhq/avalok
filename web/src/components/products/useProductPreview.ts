import { useEffect, useState } from 'react'
import { api } from '../../lib/api'
import type { AccessPreview, ProductRule } from '../../lib/types'
import { useDebouncedValue } from '../../lib/useDebouncedValue'

/** Debounced "these rules match N sources you can see" preview; aborts stale requests. */
export function useProductPreview(rules: ProductRule[], enabled = true, delay = 350) {
  const key = enabled ? JSON.stringify(rules) : ''
  const debounced = useDebouncedValue(key, delay)
  const [state, setState] = useState<{ key: string; data?: AccessPreview; error?: unknown }>({ key: '' })

  useEffect(() => {
    if (!debounced) return
    const ctrl = new AbortController()
    api.previewProduct(JSON.parse(debounced) as ProductRule[], ctrl.signal)
      .then(data => setState({ key: debounced, data }))
      .catch(error => { if (!ctrl.signal.aborted) setState(s => ({ key: debounced, data: s.data, error })) })
    return () => ctrl.abort()
  }, [debounced])

  return {
    data: key ? state.data : undefined,
    error: state.key === key ? state.error : undefined,
    loading: !!key && state.key !== key,
  }
}
