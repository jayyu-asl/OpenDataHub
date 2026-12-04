package keystore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"filippo.io/age"
)

const (
	fileMode         = 0o600
	temporaryPattern = ".odh-keystore-"
)

type Option func(*openSettings)

type openSettings struct {
	dnsName     string
	publicRoots *PublicRoots
}

func ExpectedDNSName(name string) Option {
	return func(settings *openSettings) {
		settings.dnsName = name
	}
}

func WithPublicRoots(roots *PublicRoots) Option {
	return func(settings *openSettings) {
		settings.publicRoots = roots
	}
}

func Open(ctx context.Context, path, passphrase string, options ...Option) (Identity, error) {
	if err := ctx.Err(); err != nil {
		return Identity{}, err
	}

	settings := settingsOf(options)
	return openWith(path, passphrase, settings)
}

func OpenSealed(ctx context.Context, source []byte, passphrase string, options ...Option) (Identity, error) {
	if err := ctx.Err(); err != nil {
		return Identity{}, err
	}

	return decode(source, passphrase, settingsOf(options))
}

func Seal(ctx context.Context, path, passphrase string, identity Identity) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if passphrase == "" {
		return ErrPassphraseMissing
	}
	if identity.SchemaVersion != SchemaVersion {
		return fmt.Errorf("%w: %d", ErrSchemaVersion, identity.SchemaVersion)
	}
	return seal(path, passphrase, identity)
}

func settingsOf(options []Option) openSettings {
	settings := openSettings{}
	for _, option := range options {
		option(&settings)
	}
	if settings.publicRoots == nil {
		settings.publicRoots = SystemPublicRoots()
	}
	return settings
}

func openWith(path, passphrase string, settings openSettings) (Identity, error) {
	if passphrase == "" {
		return Identity{}, ErrPassphraseMissing
	}
	source, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Identity{}, fmt.Errorf("%w: %s", ErrNotFound, path)
		}
		return Identity{}, fmt.Errorf("%w: %s", ErrUnreadable, path)
	}

	return decode(source, passphrase, settings)
}

func decode(source []byte, passphrase string, settings openSettings) (Identity, error) {
	if passphrase == "" {
		return Identity{}, ErrPassphraseMissing
	}

	stored, err := decrypt(source, passphrase)
	if err != nil {
		return Identity{}, err
	}
	identity, err := upgrade(stored, time.Now().UTC())
	if err != nil {
		return Identity{}, err
	}
	if err := validate(identity, time.Now().UTC(), settings.dnsName, settings.publicRoots); err != nil {
		return Identity{}, err
	}
	return identity, nil
}

func seal(path, passphrase string, identity Identity) error {
	document, err := json.Marshal(identity)
	if err != nil {
		return fmt.Errorf("%w: the identity cannot be encoded: %v", ErrCorrupt, err)
	}

	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return fmt.Errorf("%w: the encryption cannot be prepared: %v", ErrWrite, err)
	}

	var sealed bytes.Buffer
	writer, err := age.Encrypt(&sealed, recipient)
	if err != nil {
		return fmt.Errorf("%w: the identity cannot be encrypted: %v", ErrWrite, err)
	}
	if _, err := writer.Write(document); err != nil {
		return fmt.Errorf("%w: the identity cannot be encrypted: %v", ErrWrite, err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("%w: the identity cannot be encrypted: %v", ErrWrite, err)
	}
	return writeAtomically(path, sealed.Bytes())
}

func decrypt(source []byte, passphrase string) (document, error) {
	identity, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return document{}, fmt.Errorf("%w: the payload carries no passphrase stanza", ErrCorrupt)
	}

	plaintext, err := age.Decrypt(bytes.NewReader(source), identity)
	if err != nil {
		return document{}, classifyDecryption(err)
	}
	payload, err := io.ReadAll(plaintext)
	if err != nil {
		return document{}, classifyDecryption(err)
	}

	var stored document
	if err := json.Unmarshal(payload, &stored); err != nil {
		return document{}, fmt.Errorf("%w: the payload is not a keystore document", ErrCorrupt)
	}
	return stored, nil
}

func classifyDecryption(err error) error {
	if errors.Is(err, age.ErrIncorrectIdentity) {
		return ErrPassphrase
	}
	return fmt.Errorf("%w: %v", ErrCorrupt, err)
}

func writeAtomically(path string, payload []byte) error {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, temporaryPattern)
	if err != nil {
		return fmt.Errorf("%w: no temporary file in %s", ErrWrite, directory)
	}
	name := temporary.Name()
	discard := func() {
		_ = temporary.Close()
		_ = os.Remove(name)
	}

	if err := temporary.Chmod(fileMode); err != nil {
		discard()
		return fmt.Errorf("%w: %v", ErrWrite, err)
	}
	if _, err := temporary.Write(payload); err != nil {
		discard()
		return fmt.Errorf("%w: %v", ErrWrite, err)
	}
	if err := temporary.Sync(); err != nil {
		discard()
		return fmt.Errorf("%w: %v", ErrWrite, err)
	}
	if err := temporary.Close(); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("%w: %v", ErrWrite, err)
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("%w: %v", ErrWrite, err)
	}
	return nil
}
