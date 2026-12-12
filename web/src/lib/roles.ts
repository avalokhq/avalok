// Role display helpers (viewer < operator < editor < admin).
import type { Role } from './types'
import type { Tone } from './statusTone'

export const ROLE_TONE: Record<Role, Tone> = {
  viewer: 'neutral',
  operator: 'info',
  editor: 'accent',
  admin: 'warning',
}

export const ROLE_HELP: Record<Role, string> = {
  viewer: 'Can tail live logs and read files.',
  operator: 'Can tail, read, search and download files.',
  editor: 'Can also create and edit sources and services.',
  admin: 'Avalok admin: full access to everything.',
}
