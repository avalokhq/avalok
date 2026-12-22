package authn

import (
	"strings"
	"testing"
	"time"
)

// RFC 6238 appendix B vectors (SHA1, secret "12345678901234567890"), last 6 digits.
func TestTOTPVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	cases := map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037"}
	for ts, want := range cases {
		if got := totpAt(secret, ts/totpPeriod); got != want {
			t.Errorf("totp(%d) = %s, want %s", ts, got, want)
		}
	}
}

func TestVerifyTOTP(t *testing.T) {
	sec := newTOTPSecret()
	raw, _ := b32.DecodeString(sec)
	now := time.Unix(1_700_000_000, 0)
	step := totpStep(now)
	for _, d := range []int64{-1, 0, 1} {
		code := totpAt(raw, step+d)
		got, ok := verifyTOTP(sec, code[:3]+" "+code[3:], now)
		if !ok || got != step+d {
			t.Fatalf("drift %d: ok=%v step=%d", d, ok, got)
		}
	}
	if _, ok := verifyTOTP(sec, totpAt(raw, step+2), now); ok {
		t.Fatal("codes two steps away must be rejected")
	}
	if _, ok := verifyTOTP(sec, "12345", now); ok {
		t.Fatal("short codes must be rejected")
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes := newRecoveryCodes(10)
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 12 || strings.Count(c, "-") != 2 || seen[c] {
			t.Fatalf("bad code %q", c)
		}
		seen[c] = true
	}
	if hashRecoveryCode(codes[0]) != hashRecoveryCode(" "+strings.ToUpper(codes[0])+" ") {
		t.Fatal("recovery codes must match case- and space-insensitively")
	}
}

func TestOTPAuthURI(t *testing.T) {
	u := otpauthURI("Avalok", "jo@example.com", "ABC")
	if !strings.HasPrefix(u, "otpauth://totp/Avalok:jo@example.com?") || !strings.Contains(u, "secret=ABC") {
		t.Fatalf("uri = %s", u)
	}
	if _, err := qrDataURI(u); err != nil {
		t.Fatal(err)
	}
}
