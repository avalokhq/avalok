import { Outlet } from 'react-router-dom'
import { useCapabilities } from '../../lib/session'
import ForbiddenPage from '../../pages/ForbiddenPage'

/**
 * Route guard. Default: the user must be in at least one team (or be an admin).
 * `fleet`: admin or allowed to create sources. `admin`: the Admin area (admins, and auditors read-only).
 */
export default function RequireAccess({ need }: { need?: 'fleet' | 'admin' }) {
  const caps = useCapabilities()
  if (caps.noAccess) return <ForbiddenPage reason="no-team" />
  if (need === 'admin' && !caps.adminArea) return <ForbiddenPage reason="admin" />
  if (need === 'fleet' && !caps.canManageFleet) return <ForbiddenPage reason="fleet" />
  return <Outlet />
}
