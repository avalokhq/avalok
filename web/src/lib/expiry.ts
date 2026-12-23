// Account and grant expiry dates: ISO timestamps at the end of the picked local day.
/** "2027-03-31" → ISO timestamp at the end of that local day; '' → ''. */
export function dateToExpiry(date: string): string {
  if (!date) return ''
  const d = new Date(`${date}T23:59:59`)
  return Number.isNaN(d.getTime()) ? '' : d.toISOString()
}

/** ISO timestamp → "2027-03-31" in local time, for the date input. */
export function expiryToDate(iso: string | undefined | null): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

/** Tomorrow as "YYYY-MM-DD", the earliest pickable expiry. */
export function minExpiryDate(): string {
  const d = new Date()
  d.setDate(d.getDate() + 1)
  return expiryToDate(d.toISOString())
}

/** A date a few weeks out, a sensible default for guests. */
export function defaultGuestExpiry(days = 30): string {
  const d = new Date()
  d.setDate(d.getDate() + days)
  return dateToExpiry(expiryToDate(d.toISOString()))
}
