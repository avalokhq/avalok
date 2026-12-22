import { api } from '../../lib/api'
import { useQuery } from '../../lib/query'

/** Blocked-admin reason for RolePicker, from the server's admin registration policy. */
export function useAdminBlocked(): string | undefined {
  const roles = useQuery(['roles'], api.listRoles, { staleMs: 30_000 })
  return roles.data?.admin_registration === 'blocked'
    ? 'Admin registration is blocked: add them with another role and promote them after they sign in.'
    : undefined
}
