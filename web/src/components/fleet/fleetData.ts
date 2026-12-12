// Shared data hooks and pure helpers for the Fleet page (connections, agents, sources).
import { api, ApiError } from '../../lib/api'
import { useQuery } from '../../lib/query'
import type { Agent, KindSchema, SourceKind, SourceSchema } from '../../lib/types'
import type { DotStatus } from '../ui/StatusDot'

/** Everything the "Add connection" / "Add source" forms render from. Rarely changes. */
export function useConnectionKinds() {
  return useQuery(['connection-kinds'], () => api.connectionKinds(), { staleMs: 5 * 60_000 })
}

/** Up to 200 connections, for filters, pickers and id → name lookups. */
export function useAllConnections(enabled = true) {
  return useQuery(['connections', 'all'], () => api.listConnections({ limit: 200 }), { enabled })
}

/** Up to 200 agents, for filters, pickers and id → name lookups. */
export function useAllAgents(enabled = true) {
  return useQuery(['agents', 'all'], () => api.listAgents({ limit: 200 }), { enabled })
}

/** One request for service names, so source rows can show "payments-api" instead of an id. */
export function useServiceNames() {
  const q = useQuery(['services', 'names'], () => api.listServices({ limit: 500, sort: 'name' }), { staleMs: 60_000 })
  const map = new Map<string, string>()
  for (const s of q.data?.items ?? []) map.set(s.id, s.display_name || s.name)
  return map
}

// ── Kinds ─────────────────────────────────────────────────

export const CATEGORY_ORDER = ['kubernetes', 'object-storage', 'host'] as const

export const CATEGORY_LABELS: Record<string, { title: string; description: string }> = {
  kubernetes: { title: 'Kubernetes', description: 'Read pod and container logs straight from a cluster API.' },
  'object-storage': { title: 'Object storage', description: 'Log files archived in S3, Azure or Google Cloud buckets.' },
  host: { title: 'Hosts', description: 'Servers reached over SSH or WinRM, without installing an agent.' },
}

export function categoryLabel(category: string): string {
  return CATEGORY_LABELS[category]?.title ?? category.replace(/[-_]/g, ' ').replace(/^\w/, c => c.toUpperCase())
}

/** Kinds grouped by category in a stable order (known categories first). The `agent` kind is enrolled, not created. */
export function groupKinds(kinds: KindSchema[]): { category: string; kinds: KindSchema[] }[] {
  const groups = new Map<string, KindSchema[]>()
  for (const k of kinds) {
    if (k.kind === 'agent') continue
    const list = groups.get(k.category) ?? []
    list.push(k)
    groups.set(k.category, list)
  }
  const rank = (c: string) => {
    const i = (CATEGORY_ORDER as readonly string[]).indexOf(c)
    return i === -1 ? CATEGORY_ORDER.length : i
  }
  return [...groups.entries()]
    .sort(([a], [b]) => rank(a) - rank(b) || a.localeCompare(b))
    .map(([category, list]) => ({ category, kinds: list }))
}

const HOST_SOURCE_KINDS: SourceKind[] = ['file', 'journald', 'docker', 'iis', 'eventlog']

/** Source schemas an agent can provide: the `agent` kind's schemas, else every host-type schema. */
export function agentSourceSchemas(kinds: KindSchema[]): SourceSchema[] {
  const agentKind = kinds.find(k => k.kind === 'agent')
  if (agentKind && agentKind.sources.length > 0) return agentKind.sources
  const seen = new Map<string, SourceSchema>()
  for (const k of kinds) for (const s of k.sources) if (HOST_SOURCE_KINDS.includes(s.kind) && !seen.has(s.kind)) seen.set(s.kind, s)
  return [...seen.values()]
}

/** Every source kind any connection kind declares (for the Sources filter). */
export function allSourceSchemas(kinds: KindSchema[]): SourceSchema[] {
  const seen = new Map<string, SourceSchema>()
  for (const k of kinds) for (const s of k.sources) if (!seen.has(s.kind)) seen.set(s.kind, s)
  return [...seen.values()].sort((a, b) => a.display_name.localeCompare(b.display_name))
}

// ── Agents ────────────────────────────────────────────────

function parseVersion(v: string): number[] | null {
  const m = /^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?/.exec(v.trim())
  if (!m) return null
  return [Number(m[1]), Number(m[2] ?? 0), Number(m[3] ?? 0)]
}

/** Semver-ish compare: <0 when a is older than b. Pre-release suffixes sort before the release. */
export function compareVersions(a: string, b: string): number {
  const pa = parseVersion(a)
  const pb = parseVersion(b)
  if (!pa || !pb) return 0
  for (let i = 0; i < 3; i++) if (pa[i] !== pb[i]) return pa[i] - pb[i]
  const preA = a.includes('-')
  const preB = b.includes('-')
  if (preA !== preB) return preA ? -1 : 1
  return 0
}

/** Newest version reported by any agent, or undefined. */
export function newestVersion(agents: Agent[]): string | undefined {
  let best: string | undefined
  for (const a of agents) {
    if (!a.version || !parseVersion(a.version)) continue
    if (!best || compareVersions(a.version, best) > 0) best = a.version
  }
  return best
}

export function agentDot(a: Agent): { status: DotStatus; label: string } {
  if (a.revoked) return { status: 'idle', label: 'Revoked' }
  if (a.connected) return { status: 'live', label: 'Connected' }
  return { status: a.last_seen_at ? 'error' : 'idle', label: a.last_seen_at ? 'Disconnected' : 'Never connected' }
}

/** "linux/amd64" with friendly casing. */
export function platformOf(a: Agent): string {
  return [a.os, a.arch].filter(Boolean).join(' / ') || '—'
}

// ── Errors ────────────────────────────────────────────────

/** `details.used_by` of a 409 in_use, as readable counts ("3 sources, 1 service") and a source count. */
export function usedBySummary(err: unknown): { text: string; sources: number } | null {
  if (!(err instanceof ApiError) || err.status !== 409) return null
  const usedBy = err.details?.used_by
  if (typeof usedBy === 'number') return { text: `${usedBy} source${usedBy === 1 ? '' : 's'}`, sources: usedBy }
  if (!usedBy || typeof usedBy !== 'object') return { text: 'existing sources', sources: 0 }
  const parts: string[] = []
  let sources = 0
  for (const [k, v] of Object.entries(usedBy as Record<string, unknown>)) {
    const n = typeof v === 'number' ? v : Array.isArray(v) ? v.length : 0
    if (!n) continue
    const word = k.replace(/s$/, '')
    parts.push(`${n} ${word}${n === 1 ? '' : 's'}`)
    if (k.startsWith('source')) sources += n
  }
  return { text: parts.join(', ') || 'existing sources', sources }
}

// ── Enrollment ────────────────────────────────────────────

export const EXPIRY_OPTIONS: { value: string; label: string; hours?: number }[] = [
  { value: '1', label: '1 hour', hours: 1 },
  { value: '24', label: '24 hours', hours: 24 },
  { value: '168', label: '7 days', hours: 168 },
  { value: '720', label: '30 days', hours: 720 },
  { value: 'never', label: 'Never' },
]

const shQuote = (s: string) => `'${s.replace(/'/g, `'\\''`)}'`
const jsonQuote = (s: string) => JSON.stringify(s)

/** AWS Systems Manager Run Command examples targeting instances by tag. */
export function awsSsmCommand(installCmd: string, windows: boolean): string {
  const doc = windows ? 'AWS-RunPowerShellScript' : 'AWS-RunShellScript'
  return [
    'aws ssm send-command \\',
    `  --document-name "${doc}" \\`,
    '  --targets "Key=tag:Role,Values=web" \\',
    '  --comment "Install Avalok agent" \\',
    `  --parameters ${shQuote(`commands=[${jsonQuote(installCmd)}]`)}`,
  ].join('\n')
}

/** Azure VM Run Command example for one VM. */
export function azureRunCommand(installCmd: string, windows: boolean): string {
  return [
    'az vm run-command invoke \\',
    '  --resource-group my-rg --name my-vm \\',
    `  --command-id ${windows ? 'RunPowerShellScript' : 'RunShellScript'} \\`,
    `  --scripts ${shQuote(installCmd)}`,
  ].join('\n')
}
