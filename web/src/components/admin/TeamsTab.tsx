import { useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Pencil, Plus, SearchX, ShieldCheck, Trash2, UsersRound } from 'lucide-react'
import { api, errorMessage, itemsOf } from '../../lib/api'
import { invalidate, useQuery } from '../../lib/query'
import type { Team } from '../../lib/types'
import { ErrorAlert } from '../forms/QueryState'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import DataTable, { type Column } from '../ui/DataTable'
import { ActionMenu } from '../ui/Dropdown'
import EmptyState from '../ui/EmptyState'
import { useConfirm, useToast } from '../ui/feedbackContext'
import { SearchInput } from '../ui/Input'
import { compareRoles, highestRole, ROLE_LABEL } from './adminHelpers'
import { useCapabilities } from '../../lib/session'
import BuiltInRolesModal from './BuiltInRoles'
import { RoleHelpButton } from './RoleTable'
import TeamEditor from './TeamEditor'
import { Chips } from './UserBits'

export default function TeamsTab() {
  const confirm = useConfirm()
  const toast = useToast()
  const { data, error, loading, refetch } = useQuery(['teams'], api.listTeams)
  const teams = useMemo(() => itemsOf(data), [data])
  const [q, setQ] = useState('')
  const [editing, setEditing] = useState<Team | 'new' | null>(null)
  const canManage = useCapabilities().can('teams.manage')
  const [params, setParams] = useSearchParams()
  const showRoles = params.get('roles') === '1'
  function setShowRoles(v: boolean) {
    setParams(p => {
      const n = new URLSearchParams(p)
      if (v) n.set('roles', '1')
      else n.delete('roles')
      return n
    }, { replace: true })
  }

  const shown = useMemo(() => {
    const s = q.trim().toLowerCase()
    if (!s) return teams
    return teams.filter(t => t.name.toLowerCase().includes(s) || (t.description ?? '').toLowerCase().includes(s) || (t.idp_groups ?? []).some(g => g.toLowerCase().includes(s)))
  }, [teams, q])

  async function remove(t: Team) {
    if (!(await confirm({
      title: `Delete team "${t.name}"?`,
      description: `${(t.policies ?? []).length === 1 ? 'Its policy stops' : `Its ${(t.policies ?? []).length} policies stop`} applying right away. Members lose the access it granted, and their open live tails on those sources close within seconds.`,
      confirmLabel: 'Delete team',
      danger: true,
    }))) return
    try {
      await api.deleteTeam(t.id)
      invalidate('teams', 'users', 'me')
      toast.success(`Team "${t.name}" deleted`)
    } catch (err) {
      toast.error("Couldn't delete the team", errorMessage(err))
    }
  }

  const columns: Column<Team>[] = [
    {
      key: 'name',
      header: 'Team',
      sortValue: t => t.name,
      render: t => (
        <div className="min-w-0">
          <div className="truncate text-sm font-medium text-fg">{t.name}</div>
          {t.description && <div className="truncate text-xs text-fg-muted">{t.description}</div>}
        </div>
      ),
    },
    { key: 'groups', header: 'IdP groups', render: t => <Chips values={t.idp_groups} max={3} empty="None" /> },
    { key: 'members', header: 'Direct members', numeric: true, sortValue: t => t.members?.length ?? 0, render: t => t.members?.length ?? 0 },
    { key: 'policies', header: 'Policies', numeric: true, sortValue: t => t.policies?.length ?? 0, render: t => t.policies?.length ?? 0 },
    {
      key: 'role',
      header: 'Highest role',
      sortValue: t => compareRoles(highestRole(t.policies), undefined),
      render: t => {
        const r = highestRole(t.policies)
        return r ? <Badge tone="accent">{ROLE_LABEL[r]}</Badge> : <Badge tone="warning">No access</Badge>
      },
    },
    ...(!canManage ? [] : [{
      key: 'actions',
      header: <span className="sr-only">Actions</span>,
      className: 'w-12',
      render: t => (
        <ActionMenu
          label={`Actions for ${t.name}`}
          items={[
            { label: 'Edit', icon: <Pencil />, onClick: () => setEditing(t) },
            { separator: true },
            { label: 'Delete', icon: <Trash2 />, danger: true, onClick: () => void remove(t) },
          ]}
        />
      ),
    } satisfies Column<Team>]),
  ]

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-3">
        <SearchInput value={q} onChange={setQ} placeholder="Filter teams or groups…" wrapperClassName="w-full sm:w-72" aria-label="Filter teams" />
        <div className="ml-auto flex items-center gap-2">
          <Button variant="ghost" size="sm" leftIcon={<ShieldCheck className="size-4" />} onClick={() => setShowRoles(true)}>Built-in roles</Button>
          <RoleHelpButton />
          {canManage && <Button leftIcon={<Plus className="size-4" />} onClick={() => setEditing('new')}>New team</Button>}
        </div>
      </div>

      {error ? (
        <ErrorAlert error={error} onRetry={refetch} title="Couldn't load teams" />
      ) : (
        <DataTable
          columns={columns}
          data={shown}
          keyFn={t => t.id}
          loading={loading}
          initialSort={{ key: 'name', dir: 'asc' }}
          onRowClick={t => setEditing(t)}
          rowLabel={t => (canManage ? `Edit ${t.name}` : `View ${t.name}`)}
          empty={teams.length > 0 ? (
            <EmptyState
              compact
              tone="neutral"
              icon={<SearchX />}
              title="No teams match"
              action={<Button size="sm" variant="secondary" onClick={() => setQ('')}>Clear filter</Button>}
            />
          ) : (
            <EmptyState
              compact
              icon={<UsersRound />}
              title="No teams yet"
              description="Teams decide who sees which logs. Map an IdP group to a team, then add a policy such as “Viewer on env = prod”."
              action={canManage ? <Button size="sm" leftIcon={<Plus className="size-4" />} onClick={() => setEditing('new')}>Create the first team</Button> : undefined}
            />
          )}
        />
      )}

      {editing && (
        <TeamEditor
          team={editing === 'new' ? undefined : editing}
          onClose={() => setEditing(null)}
          onSaved={() => setEditing(null)}
          readOnly={!canManage}
        />
      )}
      {showRoles && <BuiltInRolesModal onClose={() => setShowRoles(false)} />}
    </div>
  )
}
