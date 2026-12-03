package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	MinPasswordLength = 12

	argonName       = "argon2id"
	argonVersion    = argon2.Version
	argonMemory     = 19456
	argonIterations = 2
	argonThreads    = 1
	argonSaltLength = 16
	argonKeyLength  = 32

	saltBound      = 8 * 1024
	memoryBound    = 1 << 20
	iterationBound = 16
	threadBound    = 64
)

var ErrPasswordTooShort = errors.New("auth: the password is shorter than the minimum")

func HashPassword(password string) (string, error) {
	if utf8.RuneCountInString(password) < MinPasswordLength {
		return "", ErrPasswordTooShort
	}

	salt := make([]byte, argonSaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: cannot draw a password salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, argonIterations, argonMemory, argonThreads, argonKeyLength)

	return fmt.Sprintf("$%s$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argonName,
		argonVersion,
		argonMemory,
		argonIterations,
		argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

func verifyPassword(password string, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != argonName {
		return false
	}

	version, err := param(parts[2], "v")
	if err != nil || version != int(argonVersion) {
		return false
	}

	memory, err := param(parts[3], "m")
	if err != nil || memory < saltBound || memory > memoryBound {
		return false
	}
	iterations, err := param(parts[3], "t")
	if err != nil || iterations < 1 || iterations > iterationBound {
		return false
	}
	threads, err := param(parts[3], "p")
	if err != nil || threads < 1 || threads > threadBound {
		return false
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) == 0 || len(salt) > saltBound {
		return false
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) == 0 || len(key) > argonKeyLength*4 {
		return false
	}

	computed := argon2.IDKey([]byte(password), salt, uint32(iterations), uint32(memory), uint8(threads), uint32(len(key)))
	return subtle.ConstantTimeCompare(computed, key) == 1
}

func param(segment string, name string) (int, error) {
	for _, field := range strings.Split(segment, ",") {
		key, value, found := strings.Cut(field, "=")
		if !found || key != name {
			continue
		}
		return strconv.Atoi(value)
	}
	return 0, fmt.Errorf("auth: the password digest carries no %s parameter", name)
}

func secretHash(raw string) string {
	digest := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(digest[:])
}
