// Role display helpers (viewer < operator < editor < admin).
import type { GlobalRole, Role } from './types'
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

// Built-in global roles (Admin, Auditor, Product Owner, Observer).

export const GLOBAL_ROLES: GlobalRole[] = ['admin', 'auditor', 'product_owner', 'observer']

export const GLOBAL_ROLE_LABEL: Record<GlobalRole, string> = {
  admin: 'Admin',
  auditor: 'Auditor',
  product_owner: 'Product Owner',
  observer: 'Observer',
}

export const GLOBAL_ROLE_TONE: Record<GlobalRole, Tone> = {
  admin: 'warning',
  auditor: 'info',
  product_owner: 'accent',
  observer: 'neutral',
}

export const GLOBAL_ROLE_HELP: Record<GlobalRole, string> = {
  admin: 'Full access to everything: all logs, users, teams, sign-in, settings and the fleet.',
  auditor: 'Reads every log and the audit log, and sees users, teams and settings without changing anything.',
  product_owner: 'Works with the logs of the products assigned to them, edits those products and decides who can view them.',
  observer: 'Views only the logs assigned to them, through a team or a product.',
}
