// Shared field look: same height as Button md, sunken fill, accent border + soft ring on focus.
export const fieldBase =
  'w-full rounded-control border border-line bg-surface-sunken text-sm text-fg placeholder:text-fg-faint ' +
  'transition-[border-color,box-shadow] duration-150 hover:border-line-strong ' +
  'focus:border-accent focus:outline-none focus:ring-3 focus:ring-accent-soft focus-visible:outline-none ' +
  'disabled:cursor-not-allowed disabled:opacity-50 aria-[invalid=true]:border-danger'

/**
 * Portaled layers (select lists, menus, popovers) carry data-floating. A click inside any of them
 * is not an "outside click" for another, so a Select inside a Popover doesn't close it.
 */
export const insideFloating = (t: EventTarget | null) => t instanceof Element && !!t.closest('[data-floating]')
