import { useEffect, useState } from 'react'
import { api } from '../../lib/api'
import type { AccessPreview, Selector } from '../../lib/types'

type Target = Selector | { product_id: string }
import { useDebouncedValue } from '../../lib/useDebouncedValue'

interface PreviewState {
  key: string
  data?: AccessPreview
  error?: unknown
}

/**
 * Live "this selector matches N sources" preview. Debounced; an in-flight request is aborted
 * when the selector changes. The last result stays visible (dimmed by the caller) while loading.
 */
export function useAccessPreview(selector: Target, delay = 400) {
  const key = JSON.stringify(selector)
  const debouncedKey = useDebouncedValue(key, delay)
  const [state, setState] = useState<PreviewState>({ key: '' })

  useEffect(() => {
    const ctrl = new AbortController()
    api.previewAccess(JSON.parse(debouncedKey) as Target, ctrl.signal)
      .then(data => setState({ key: debouncedKey, data }))
      .catch(error => {
        if (ctrl.signal.aborted) return
        setState(s => ({ key: debouncedKey, data: s.data, error }))
      })
    return () => ctrl.abort()
  }, [debouncedKey])

  return {
    data: state.data,
    error: state.key === key ? state.error : undefined,
    loading: state.key !== key,
  }
}
