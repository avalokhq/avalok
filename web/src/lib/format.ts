/** "1 service", "3 services" */
export const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`

export function formatBytes(bytes: number): string {
  if (!bytes) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)))
  return `${(bytes / Math.pow(1024, i)).toFixed(i > 0 ? 1 : 0)} ${units[i]}`
}

/** "Mar 4, 2026 14:05", or "—" for empty/invalid input. */
export function formatDateTime(iso: string): string {
  if (!iso) return '—'
  const d = new Date(iso)
  if (isNaN(d.getTime())) return '—'
  return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' })
    + ' ' + d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
}

/** How log times are shown. */
export type LogTimeFormat = 'time' | 'datetime' | 'iso'

const partsFormatters = new Map<string, Intl.DateTimeFormat>()
function partsFormatter(zone: string): Intl.DateTimeFormat {
  let f = partsFormatters.get(zone)
  if (!f) {
    f = new Intl.DateTimeFormat('en-US', {
      timeZone: zone === 'local' ? undefined : zone,
      hourCycle: 'h23', year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit',
    })
    partsFormatters.set(zone, f)
  }
  return f
}

/** True if the browser knows this IANA time zone (or it is "local"). */
export function isTimeZone(zone: string): boolean {
  if (zone === 'local') return true
  try {
    partsFormatter(zone)
    return true
  } catch {
    return false
  }
}


/** Short zone name for headers: "UTC", "Berlin"; empty for local. */
export function zoneShortName(zone: string): string {
  if (zone === 'local') return ''
  if (zone === 'UTC') return 'UTC'
  return zone.split('/').pop()!.replace(/_/g, ' ')
}

/** The browser's own time zone, e.g. "Asia/Kolkata". */
export function localTimeZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || 'local'
}

/**
 * Log row time in a zone ("local", "UTC" or an IANA name), 24h with milliseconds:
 * time "14:05:09.123", datetime "2026-12-19 14:05:09.123", iso "2026-12-19T14:05:09.123+05:30".
 */
export function formatLogTime(ts: string, format: LogTimeFormat = 'time', zone = 'local'): string {
  if (!ts) return ''
  const d = new Date(ts)
  const t = d.getTime()
  if (isNaN(t)) return ts
  const p: Record<string, string> = {}
  for (const part of partsFormatter(zone).formatToParts(d)) p[part.type] = part.value
  const ms = String(((t % 1000) + 1000) % 1000).padStart(3, '0')
  const time = `${p.hour}:${p.minute}:${p.second}.${ms}`
  if (format === 'time') return time
  const date = `${p.year}-${p.month}-${p.day}`
  if (format === 'datetime') return `${date} ${time}`
  // Offset = wall clock in the zone minus UTC.
  const wall = Date.UTC(+p.year, +p.month - 1, +p.day, +p.hour, +p.minute, +p.second)
  const off = Math.round((wall - (t - (t % 1000))) / 60000)
  const sign = off < 0 ? '-' : '+'
  const abs = Math.abs(off)
  const offset = off === 0 ? 'Z' : `${sign}${String(Math.floor(abs / 60)).padStart(2, '0')}:${String(abs % 60).padStart(2, '0')}`
  return `${date}T${time}${offset}`
}

const RTF = typeof Intl !== 'undefined' && 'RelativeTimeFormat' in Intl ? new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' }) : null

/** "3 minutes ago", "in 2 days", or "—". */
export function formatRelative(iso: string | undefined | null, now = Date.now()): string {
  if (!iso) return '—'
  const t = new Date(iso).getTime()
  if (isNaN(t)) return '—'
  const s = Math.round((t - now) / 1000)
  const abs = Math.abs(s)
  if (abs < 45) return s <= 0 ? 'just now' : 'in a few seconds'
  const steps: [number, Intl.RelativeTimeFormatUnit][] = [[60, 'second'], [3600, 'minute'], [86400, 'hour'], [604800, 'day'], [2629800, 'week'], [31557600, 'month'], [Infinity, 'year']]
  const divs: Record<string, number> = { second: 1, minute: 60, hour: 3600, day: 86400, week: 604800, month: 2629800, year: 31557600 }
  for (const [limit, unit] of steps) {
    if (abs < limit) {
      const v = Math.round(s / divs[unit])
      return RTF ? RTF.format(v, unit) : `${Math.abs(v)} ${unit}${Math.abs(v) === 1 ? '' : 's'} ${v < 0 ? 'ago' : 'from now'}`
    }
  }
  return formatDateTime(iso)
}

/** 1234 → "1,234". */
export const formatCount = (n: number) => n.toLocaleString()

/** 3725 → "1h 2m". */
export function formatDuration(seconds: number): string {
  const d = Math.floor(seconds / 86400)
  const h = Math.floor((seconds % 86400) / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  if (d) return `${d}d ${h}h`
  if (h) return `${h}h ${m}m`
  if (m) return `${m}m`
  return `${Math.floor(seconds)}s`
}
