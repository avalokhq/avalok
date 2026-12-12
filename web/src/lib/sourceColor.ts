// Stable per-instance color from the source palette (--color-source-0..9).

export const SOURCE_BG = [
  'bg-source-0', 'bg-source-1', 'bg-source-2', 'bg-source-3', 'bg-source-4',
  'bg-source-5', 'bg-source-6', 'bg-source-7', 'bg-source-8', 'bg-source-9',
] as const

export const SOURCE_TEXT = [
  'text-source-0', 'text-source-1', 'text-source-2', 'text-source-3', 'text-source-4',
  'text-source-5', 'text-source-6', 'text-source-7', 'text-source-8', 'text-source-9',
] as const

export function hashString(s: string): number {
  let h = 0
  for (let i = 0; i < s.length; i++) h = ((h << 5) - h + s.charCodeAt(i)) | 0
  return Math.abs(h)
}

export function sourceColorIndex(name: string): number {
  return hashString(name) % SOURCE_BG.length
}

/** CSS color value, for inline styles (e.g. a border-left). */
export function getSourceColor(name: string): string {
  return `var(--color-source-${sourceColorIndex(name)})`
}
