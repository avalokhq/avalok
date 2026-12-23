import { useCallback, useEffect, useMemo, useState } from 'react'
import { Navigate, useLocation } from 'react-router-dom'
import { api, ApiError, setUnauthenticatedHandler } from '../../lib/api'
import { SessionContext, currentReturnTo, type SessionValue } from '../../lib/session'
import type { Me } from '../../lib/types'
import { AvalokWordmark } from '../ui/AvalokLogo'
import Spinner from '../ui/Spinner'
import { ErrorAlert } from '../forms/QueryState'

type State =
  | { kind: 'loading' }
  | { kind: 'ready'; me: Me }
  | { kind: 'signed-out' }
  | { kind: 'error'; error: unknown }

/**
 * Loads /me before rendering the app. A 401 anywhere (here or from any later API call) sends the
 * user to /login?return_to=<current page>, so an expired session lands back where it was.
 */
export default function SessionGate({ children }: { children: React.ReactNode }) {
  const [state, setState] = useState<State>({ kind: 'loading' })
  const location = useLocation()

  const load = useCallback(async () => {
    try {
      const me = await api.me()
      setState({ kind: 'ready', me })
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) setState({ kind: 'signed-out' })
      else setState({ kind: 'error', error: err })
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  useEffect(() => {
    setUnauthenticatedHandler(() => setState({ kind: 'signed-out' }))
    return () => setUnauthenticatedHandler(null)
  }, [])

  const logout = useCallback(async () => {
    try { await api.logout() } catch { /* the session is gone either way */ }
    setState({ kind: 'signed-out' })
  }, [])

  const value = useMemo<SessionValue | null>(
    () => (state.kind === 'ready' ? { me: state.me, refresh: load, logout } : null),
    [state, load, logout],
  )

  if (state.kind === 'signed-out') {
    const rt = currentReturnTo()
    return <Navigate to={rt === '/' ? '/login' : `/login?return_to=${encodeURIComponent(rt)}`} replace state={{ from: location }} />
  }

  if (state.kind === 'error') {
    return (
      <div className="flex min-h-screen items-center justify-center bg-canvas px-4">
        <div className="w-full max-w-md">
          <div className="mb-6 flex justify-center"><AvalokWordmark height={22} /></div>
          <ErrorAlert error={state.error} title="Can't reach the Avalok server" onRetry={() => { setState({ kind: 'loading' }); void load() }} />
        </div>
      </div>
    )
  }

  if (!value) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-canvas" aria-busy="true">
        <Spinner />
      </div>
    )
  }

  // A generated password must be changed first; the API refuses everything else until then.
  if (value.me.must_change_password && location.pathname !== '/profile') {
    return <Navigate to="/profile#password" replace />
  }

  return <SessionContext.Provider value={value}>{children}</SessionContext.Provider>
}
