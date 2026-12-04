package auth

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

const (
	SecretBytes     = 32
	CookieName      = "odh_session"
	CSRFTokenHeader = "X-CSRF-Token"
	idBytes         = 16
)

func newSecret() (string, string, error) {
	buffer := make([]byte, SecretBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", "", fmt.Errorf("auth: cannot draw a secret: %w", err)
	}
	raw := base64.RawURLEncoding.EncodeToString(buffer)
	return raw, secretHash(raw), nil
}

func newID() (string, error) {
	buffer := make([]byte, idBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("auth: cannot draw an identifier: %w", err)
	}
	return hex.EncodeToString(buffer), nil
}
