// Package shellutil quotes untrusted values for POSIX shells and PowerShell.
package shellutil

import (
	"fmt"
	"strings"
)

// Quote wraps a value in POSIX single quotes, escaping any embedded
// single quotes. The result is safe to interpolate into a shell command
// string without risk of injection.
//
//	Quote("hello world")       => 'hello world'
//	Quote("it's dangerous")    => 'it'"'"'s dangerous'
//	Quote("/var/log/x; rm -rf /") => '/var/log/x; rm -rf /'
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// QuoteAll quotes every value and joins them with spaces.
func QuoteAll(values []string) string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = Quote(v)
	}
	return strings.Join(out, " ")
}

// HasGlob reports whether s contains shell glob metacharacters (*, ? or [).
func HasGlob(s string) bool {
	return strings.ContainsAny(s, "*?[")
}

// GlobQuote quotes a shell glob pattern so that only the wildcards *, ? and simple bracket
// classes such as [0-9] stay active; everything else is single-quoted. Bracket classes may
// only contain letters, digits and . _ - ! ^ so they cannot smuggle shell syntax.
//
//	GlobQuote("/var/log/my app/*.log") => '/var/log/my app/'*'.log'
func GlobQuote(pattern string) (string, error) {
	var out, lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			out.WriteString(Quote(lit.String()))
			lit.Reset()
		}
	}
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch c {
		case '*', '?':
			flush()
			out.WriteByte(c)
		case '[':
			end := strings.IndexByte(pattern[i+1:], ']')
			if end < 0 {
				return "", fmt.Errorf("unclosed [ in pattern %q", pattern)
			}
			class := pattern[i+1 : i+1+end]
			if class == "" || !safeClass(class) {
				return "", fmt.Errorf("unsupported character class [%s] in pattern %q", class, pattern)
			}
			flush()
			out.WriteString("[" + class + "]")
			i += end + 1
		default:
			lit.WriteByte(c)
		}
	}
	flush()
	return out.String(), nil
}

func safeClass(s string) bool {
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.', r == '_', r == '-', r == '!', r == '^':
		default:
			return false
		}
	}
	return true
}

// PSQuote returns s as a PowerShell single-quoted string literal. PowerShell treats the
// typographic quotes U+2018..U+201B like an ASCII single quote, so those are doubled too.
//
//	PSQuote("C:\\it's") => 'C:\it''s'
func PSQuote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('\'')
	for _, r := range s {
		switch r {
		case '\'', '\u2018', '\u2019', '\u201A', '\u201B':
			b.WriteRune(r)
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}
