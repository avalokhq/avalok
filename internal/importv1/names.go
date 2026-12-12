package importv1

import (
	"fmt"
	"strings"
)

// maxName is the longest v2 object name (see nameRe in internal/api).
const maxName = 63

// sanitizeName maps a v1 name onto the v2 name rules ^[a-z0-9]([a-z0-9._-]{0,61}[a-z0-9])?$:
// lowercase, invalid characters become '-', runs of '-' collapse, ends are trimmed. fallback
// is used when nothing valid remains.
func sanitizeName(raw, fallback string) string {
	var b strings.Builder
	lastDash := false
	for _, c := range strings.ToLower(strings.TrimSpace(raw)) {
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '.', c == '_':
			b.WriteRune(c)
			lastDash = false
		default:
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	name := trimName(b.String())
	if name == "" && fallback != "" {
		return sanitizeName(fallback, "")
	}
	if name == "" {
		return "imported"
	}
	return name
}

// trimName cuts s to maxName and strips leading/trailing characters that may not start or
// end a name.
func trimName(s string) string {
	if len(s) > maxName {
		s = s[:maxName]
	}
	return strings.TrimFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
}

// nameSet hands out unique names within one import run.
type nameSet map[string]bool

// unique returns base, or base-2, base-3, ... when base is already taken, and reserves it.
func (s nameSet) unique(base string) string {
	name := base
	for i := 2; s[name]; i++ {
		suffix := fmt.Sprintf("-%d", i)
		name = trimName(base[:min(len(base), maxName-len(suffix))]) + suffix
	}
	s[name] = true
	return name
}
