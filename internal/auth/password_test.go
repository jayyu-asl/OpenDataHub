package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func TestHashPasswordRefusesAShortPassword(t *testing.T) {
	for _, password := range []string{"", "short", strings.Repeat("a", MinPasswordLength-1)} {
		if _, err := HashPassword(password); err != ErrPasswordTooShort {
			t.Fatalf("HashPassword(%d bytes) error = %v, want the policy refusal", len(password), err)
		}
	}
	if _, err := HashPassword(strings.Repeat("a", MinPasswordLength)); err != nil {
		t.Fatalf("a password at the minimum length was refused: %v", err)
	}
}

func TestHashPasswordEncodesItsParametersAndASalt(t *testing.T) {
	first, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	second, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if first == second {
		t.Fatal("two hashes of one password are equal, so the salt is not drawn per password")
	}

	parts := strings.Split(first, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		t.Fatalf("digest = %q, want the encoded argon2id form", first)
	}
	if !strings.HasPrefix(parts[2], "v=") || !strings.Contains(parts[3], "m=") || !strings.Contains(parts[3], "t=") || !strings.Contains(parts[3], "p=") {
		t.Fatalf("digest = %q, want the version and cost parameters", first)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) != argonSaltLength {
		t.Fatalf("salt = %q, want %d bytes", parts[4], argonSaltLength)
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) != argonKeyLength {
		t.Fatalf("key length = %d, want %d", len(key), argonKeyLength)
	}
}

func TestVerifyPasswordAcceptsOnlyTheRightPassword(t *testing.T) {
	encoded, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if !verifyPassword("correct horse battery staple", encoded) {
		t.Fatal("the right password was refused")
	}
	if verifyPassword("correct horse battery stapl", encoded) {
		t.Fatal("a wrong password was accepted")
	}
	if verifyPassword("", encoded) {
		t.Fatal("an empty password was accepted")
	}
}

func TestVerifyPasswordRefusesATamperedDigest(t *testing.T) {
	encoded, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	parts := strings.Split(encoded, "$")

	cases := map[string]string{
		"plaintext":         "correct horse battery staple",
		"unknown algorithm": "$bcrypt$v=19$m=19456,t=2,p=1$" + parts[4] + "$" + parts[5],
		"truncated":         strings.Join(parts[:5], "$"),
		"altered key":       "$argon2id$v=19$m=19456,t=2,p=1$" + parts[4] + "$" + flipFirstCharacter(parts[5]),
		"altered salt":      "$argon2id$v=19$m=19456,t=2,p=1$" + flipFirstCharacter(parts[4]) + "$" + parts[5],
		"absurd memory":     "$argon2id$v=19$m=999999999,t=2,p=1$" + parts[4] + "$" + parts[5],
		"no parameters":     "$argon2id$v=19$$" + parts[4] + "$" + parts[5],
	}
	for name, digest := range cases {
		t.Run(name, func(t *testing.T) {
			if verifyPassword("correct horse battery staple", digest) {
				t.Fatalf("digest %q verified", digest)
			}
		})
	}
}

func flipFirstCharacter(value string) string {
	if strings.HasPrefix(value, "A") {
		return "B" + value[1:]
	}
	return "A" + value[1:]
}

func TestNewSecretDrawsThirtyTwoBytesAndStoresOnlyTheDigest(t *testing.T) {
	raw, hash, err := newSecret()
	if err != nil {
		t.Fatalf("secret: %v", err)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		t.Fatalf("the secret is not raw base64url: %v", err)
	}
	if len(decoded) != SecretBytes {
		t.Fatalf("secret length = %d bytes, want %d", len(decoded), SecretBytes)
	}

	digest := sha256.Sum256([]byte(raw))
	if hash != hex.EncodeToString(digest[:]) {
		t.Fatalf("stored hash = %q, want the SHA-256 hex of the raw secret", hash)
	}
	if strings.Contains(hash, raw) {
		t.Fatal("the stored hash carries the raw secret")
	}

	other, _, err := newSecret()
	if err != nil {
		t.Fatalf("secret: %v", err)
	}
	if other == raw {
		t.Fatal("two drawn secrets are equal")
	}
}

func TestNewIDDrawsAnOpaqueIdentifier(t *testing.T) {
	first, err := newID()
	if err != nil {
		t.Fatalf("id: %v", err)
	}
	second, err := newID()
	if err != nil {
		t.Fatalf("id: %v", err)
	}
	if len(first) != idBytes*2 {
		t.Fatalf("id = %q, want %d hex characters", first, idBytes*2)
	}
	if first == second {
		t.Fatal("two drawn identifiers are equal")
	}
}
