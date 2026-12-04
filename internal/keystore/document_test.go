package keystore

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"filippo.io/age"
)

func TestOpenRefusesAnUnknownSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "controller.age")
	identity := Identity{SchemaVersion: SchemaVersion + 1, CreatedAt: time.Now().UTC()}
	if err := seal(path, "a passphrase", identity); err != nil {
		t.Fatalf("seal: %v", err)
	}

	_, err := Open(context.Background(), path, "a passphrase")
	if !errors.Is(err, ErrSchemaVersion) {
		t.Fatalf("err = %v, want the schema-version refusal", err)
	}
}

func TestSealRefusesAnUnknownSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "controller.age")

	err := Seal(context.Background(), path, "a passphrase", Identity{SchemaVersion: SchemaVersion + 1})
	if !errors.Is(err, ErrSchemaVersion) {
		t.Fatalf("err = %v, want the schema-version refusal", err)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("a refused seal wrote a keystore")
	}
}

func TestOpenRefusesAnAgePayloadThatIsNotADocument(t *testing.T) {
	path := filepath.Join(t.TempDir(), "controller.age")
	if err := writePayload(path, "a passphrase", []byte("not a keystore document")); err != nil {
		t.Fatalf("write the payload: %v", err)
	}

	_, err := Open(context.Background(), path, "a passphrase")
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v, want the corrupt-payload refusal", err)
	}
}

func writePayload(path, passphrase string, payload []byte) error {
	recipient, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return err
	}
	var sealed bytes.Buffer
	writer, err := age.Encrypt(&sealed, recipient)
	if err != nil {
		return err
	}
	if _, err := writer.Write(payload); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, sealed.Bytes(), 0o600)
}
