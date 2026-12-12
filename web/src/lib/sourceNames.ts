// Remembers source names seen in pickers and lists, so the tail view can label a pane
// before the stream's `subscribed` frame arrives.
const names = new Map<string, string>()

export function rememberSourceName(id: string, name: string) {
  names.set(id, name)
}

export function knownSourceName(id: string): string | undefined {
  return names.get(id)
}
