import { Navigate, Outlet } from 'react-router-dom'
import { useCapabilities } from '../../lib/session'
import ForbiddenPage from '../../pages/ForbiddenPage'

/**
 * Route guard. Default: the user has access to at least one product (or is an admin or auditor).
 * `catalog` / `fleet`: admins and auditors. `admin`: the Admin area (admins, auditors read-only).
 */
export default function RequireAccess({ need }: { need?: 'catalog' | 'fleet' | 'admin' }) {
  const caps = useCapabilities()
  if (caps.noAccess) return <ForbiddenPage reason="no-access" />
  if (need === 'admin' && !caps.adminArea) return <ForbiddenPage reason="admin" />
  if (need === 'fleet' && !caps.canViewFleet) return <ForbiddenPage reason="fleet" />
  if (need === 'catalog' && !caps.canViewCatalog) return <ForbiddenPage reason="catalog" />
  return <Outlet />
}

/** "/" is the Catalog for those who can see it; everyone else starts at their products. */
export function HomeRoute({ catalog }: { catalog: React.ReactNode }) {
  const caps = useCapabilities()
  return caps.canViewCatalog ? <>{catalog}</> : <Navigate to="/products" replace />
}
