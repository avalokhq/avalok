package authn

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"runtime"
	"strings"

	"golang.org/x/crypto/argon2"

	"github.com/avalokhq/avalok/internal/secrets"
)

// argon2id parameters (OWASP baseline: 64 MiB, 3 passes).
const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 2
	argonKeyLen  = 32
)

// hashSlots caps concurrent argon2 runs. Each one allocates argonMemory (64 MiB), so a burst
// of sign-in attempts would otherwise grow memory without bound and get the server killed.
// Extra callers wait; total hashing memory stays at most 4 × 64 MiB.
var hashSlots = make(chan struct{}, min(max(runtime.GOMAXPROCS(0), 1), 4))

// idKey is argon2.IDKey behind hashSlots, with the cost bounded so a corrupt stored hash
// can't ask for gigabytes.
func idKey(password, salt []byte, t, m uint32, p uint8, keyLen uint32) []byte {
	if t == 0 || t > 10 || m == 0 || m > 256*1024 || p == 0 || keyLen == 0 || keyLen > 64 {
		return nil
	}
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey(password, salt, t, m, p, keyLen)
}

// MinPasswordLength is enforced for local passwords.
const MinPasswordLength = 12

// HashPassword returns a PHC-formatted argon2id hash.
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := idKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// VerifyPassword checks a password against a hash produced by HashPassword.
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m uint32
	var t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := enc.DecodeString(parts[5])
	if err != nil {
		return false
	}
	got := idKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return got != nil && subtle.ConstantTimeCompare(got, want) == 1
}

// ValidatePassword enforces the local password policy.
func ValidatePassword(password string) error {
	if len(password) < MinPasswordLength {
		return fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	}
	if strings.TrimSpace(password) == "" {
		return errors.New("password must not be blank")
	}
	return nil
}

// GeneratePassword returns a random, copy-friendly password.
func GeneratePassword() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// NewToken returns a random opaque token with prefix and its storage hash.
func NewToken(prefix string) (plaintext, hash string) {
	plaintext = secrets.RandomToken(prefix, 32)
	return plaintext, HashToken(plaintext)
}

// HashToken is the lookup hash of a high-entropy token (no salt needed).
func HashToken(token string) string { return secrets.HashToken(token) }
