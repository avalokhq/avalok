// Display helpers for account types, product levels and source roles.
import type { AccessLevel, GlobalRole, Role } from './types'
import type { Tone } from './statusTone'

export const ROLE_TONE: Record<Role, Tone> = {
  read: 'neutral',
  full: 'info',
  admin: 'warning',
}

export const ROLE_LABEL: Record<Role, string> = { read: 'Read', full: 'Full', admin: 'Admin' }

export const ROLE_HELP: Record<Role, string> = {
  read: 'Can tail, read and search logs, without downloads.',
  full: 'Can tail, read, search and download logs.',
  admin: 'Avalok admin: full access to everything.',
}

// Account types (Admin, Auditor, Member, Guest).

export const GLOBAL_ROLES: GlobalRole[] = ['admin', 'auditor', 'member', 'guest']

export const GLOBAL_ROLE_LABEL: Record<GlobalRole, string> = {
  admin: 'Admin',
  auditor: 'Auditor',
  member: 'Member',
  guest: 'Guest',
}

export const GLOBAL_ROLE_TONE: Record<GlobalRole, Tone> = {
  admin: 'warning',
  auditor: 'info',
  member: 'neutral',
  guest: 'accent',
}

export const GLOBAL_ROLE_HELP: Record<GlobalRole, string> = {
  admin: 'Full access to everything: every product, the Fleet, the Catalog, users, teams, access, sign-in and settings.',
  auditor: "Reads every product's logs, the Fleet, the Catalog, the audit log, users, teams and settings, without changing anything.",
  member: 'Gets only what access grants give them, as owner or viewer of products.',
  guest: 'A third party with an expiry date. Tails, reads and searches the products granted to them, without downloads.',
}

// Levels on a product.

export const LEVEL_LABEL: Record<AccessLevel, string> = { owner: 'Owner', viewer: 'Viewer' }

export const LEVEL_TONE: Record<AccessLevel, Tone> = { owner: 'accent', viewer: 'neutral' }

export const LEVEL_HELP: Record<AccessLevel, string> = {
  owner: "Reads the product's logs and decides who else can view it.",
  viewer: "Reads the product's logs (guests: without downloads).",
}
