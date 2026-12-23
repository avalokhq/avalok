package authn

import "testing"

func TestSafeReturnTo(t *testing.T) {
	ok := []string{"/", "/catalog", "/sources/src_1?tab=logs#x", "/a/b//c"}
	bad := []string{"", "catalog", "//evil.com", "/\\evil.com", "/\t/evil.com", "/%09/evil.com\t", "/\n/evil.com",
		"\\\\evil.com", "/x\\y", "https://evil.com", "/\x00", "/\x7f"}
	for _, p := range ok {
		if got := SafeReturnTo(p); got != p {
			t.Errorf("SafeReturnTo(%q) = %q, want it kept", p, got)
		}
	}
	for _, p := range bad {
		if got := SafeReturnTo(p); got != "/" {
			t.Errorf("SafeReturnTo(%q) = %q, want /", p, got)
		}
	}
}
