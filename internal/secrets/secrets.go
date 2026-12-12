// Package secrets encrypts credentials at rest with envelope encryption.
//
// Each value gets a random 256-bit data key (DEK) used with AES-256-GCM. The DEK is wrapped by
// the key-encryption key (KEK) from AVALOK_SECRETS_KEK. Ciphertexts record which KEK wrapped
// them (a short fingerprint), so the KEK can be rotated: configure the new key as KEK and the
// old one in PreviousKEKs, then run `avalok admin rotate-kek` to re-wrap every DEK.
//
// Format: "v1.<kek-id>.<base64 wrapped-dek>.<base64 nonce||ciphertext>".
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrUnknownKey means the value was encrypted with a KEK that is not configured.
var ErrUnknownKey = errors.New("secret was encrypted with an encryption key that is not configured (check AVALOK_SECRETS_KEK / AVALOK_SECRETS_PREVIOUS_KEKS)")

// Box encrypts and decrypts values.
type Box struct {
	primary keyEntry
	all     map[string]keyEntry
}

type keyEntry struct {
	id   string
	aead cipher.AEAD
	raw  []byte
}

// New builds a Box from a base64 KEK and optional previous KEKs.
func New(kek string, previous []string) (*Box, error) {
	p, err := parseKey(kek)
	if err != nil {
		return nil, fmt.Errorf("AVALOK_SECRETS_KEK: %w", err)
	}
	b := &Box{primary: p, all: map[string]keyEntry{p.id: p}}
	for i, k := range previous {
		e, err := parseKey(k)
		if err != nil {
			return nil, fmt.Errorf("AVALOK_SECRETS_PREVIOUS_KEKS[%d]: %w", i, err)
		}
		b.all[e.id] = e
	}
	return b, nil
}

func parseKey(s string) (keyEntry, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return keyEntry{}, errors.New("must be base64 (generate with: openssl rand -base64 32)")
	}
	if len(raw) != 32 {
		return keyEntry{}, fmt.Errorf("must decode to 32 bytes, got %d (generate with: openssl rand -base64 32)", len(raw))
	}
	aead, err := newAEAD(raw)
	if err != nil {
		return keyEntry{}, err
	}
	sum := sha256.Sum256(raw)
	return keyEntry{id: hex.EncodeToString(sum[:4]), aead: aead, raw: raw}, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Derive returns a hex HMAC-SHA256 of label under the primary KEK. Used for shared internal
// secrets (hub RPC auth) so operators don't have to configure another key.
func (b *Box) Derive(label string) string {
	m := hmac.New(sha256.New, b.primary.raw)
	m.Write([]byte(label))
	return hex.EncodeToString(m.Sum(nil))
}

// KeyID is the fingerprint of the primary KEK (shown in diagnostics, never the key itself).
func (b *Box) KeyID() string { return b.primary.id }

// Encrypt seals plaintext. aad binds the ciphertext to its owner (e.g. "connection:<id>") so a
// value cannot be copied to another row.
func (b *Box) Encrypt(plaintext, aad []byte) (string, error) {
	dek := make([]byte, 32)
	if _, err := rand.Read(dek); err != nil {
		return "", err
	}
	wrapped, err := seal(b.primary.aead, dek, nil)
	if err != nil {
		return "", err
	}
	dekAEAD, err := newAEAD(dek)
	if err != nil {
		return "", err
	}
	ct, err := seal(dekAEAD, plaintext, aad)
	if err != nil {
		return "", err
	}
	enc := base64.RawStdEncoding
	return "v1." + b.primary.id + "." + enc.EncodeToString(wrapped) + "." + enc.EncodeToString(ct), nil
}

// Decrypt opens a value produced by Encrypt.
func (b *Box) Decrypt(value string, aad []byte) ([]byte, error) {
	dek, ct, err := b.unwrap(value)
	if err != nil {
		return nil, err
	}
	dekAEAD, err := newAEAD(dek)
	if err != nil {
		return nil, err
	}
	return open(dekAEAD, ct, aad)
}

// Rewrap re-encrypts the DEK of value under the primary KEK without touching the payload.
// It returns the value unchanged when it already uses the primary key.
func (b *Box) Rewrap(value string) (string, bool, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 4 || parts[0] != "v1" {
		return "", false, errors.New("malformed secret")
	}
	if parts[1] == b.primary.id {
		return value, false, nil
	}
	dek, _, err := b.unwrap(value)
	if err != nil {
		return "", false, err
	}
	wrapped, err := seal(b.primary.aead, dek, nil)
	if err != nil {
		return "", false, err
	}
	parts[1] = b.primary.id
	parts[2] = base64.RawStdEncoding.EncodeToString(wrapped)
	return strings.Join(parts, "."), true, nil
}

func (b *Box) unwrap(value string) (dek, ct []byte, err error) {
	parts := strings.Split(value, ".")
	if len(parts) != 4 || parts[0] != "v1" {
		return nil, nil, errors.New("malformed secret")
	}
	k, ok := b.all[parts[1]]
	if !ok {
		return nil, nil, ErrUnknownKey
	}
	enc := base64.RawStdEncoding
	wrapped, err := enc.DecodeString(parts[2])
	if err != nil {
		return nil, nil, errors.New("malformed secret")
	}
	if ct, err = enc.DecodeString(parts[3]); err != nil {
		return nil, nil, errors.New("malformed secret")
	}
	if dek, err = open(k.aead, wrapped, nil); err != nil {
		return nil, nil, errors.New("secret could not be decrypted (wrong encryption key?)")
	}
	return dek, ct, nil
}

// EncryptMap seals a map of secret fields as one value. An empty map encrypts to "".
func (b *Box) EncryptMap(m map[string]string, aad string) (string, error) {
	if len(m) == 0 {
		return "", nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return b.Encrypt(raw, []byte(aad))
}

// DecryptMap opens a value produced by EncryptMap. "" decrypts to an empty map.
func (b *Box) DecryptMap(value, aad string) (map[string]string, error) {
	out := map[string]string{}
	if value == "" {
		return out, nil
	}
	raw, err := b.Decrypt(value, []byte(aad))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func seal(a cipher.AEAD, plaintext, aad []byte) ([]byte, error) {
	nonce := make([]byte, a.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return a.Seal(nonce, nonce, plaintext, aad), nil
}

func open(a cipher.AEAD, data, aad []byte) ([]byte, error) {
	if len(data) < a.NonceSize() {
		return nil, errors.New("ciphertext too short")
	}
	return a.Open(nil, data[:a.NonceSize()], data[a.NonceSize():], aad)
}

// MergeSecret applies an update to existing secret fields: keys absent from update are kept,
// keys set to "" are removed, others are replaced. Returns the merged map.
func MergeSecret(existing, update map[string]string) map[string]string {
	out := make(map[string]string, len(existing)+len(update))
	for k, v := range existing {
		out[k] = v
	}
	for k, v := range update {
		if v == "" {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

// RandomToken returns a URL-safe random string with the given prefix, e.g. "avk_".
func RandomToken(prefix string, nbytes int) string {
	b := make([]byte, nbytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

// HashToken returns the hex SHA-256 of a high-entropy token for storage and lookup.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// GenerateKEK returns a new random base64 key suitable for AVALOK_SECRETS_KEK.
func GenerateKEK() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}
