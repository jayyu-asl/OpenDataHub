package recovery_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/keystore/keystoretest"
	"github.com/jayyu-asl/OpenDataHub/internal/recovery"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

func TestAPackageRoundTripsThroughTheRecoveryPassphrase(t *testing.T) {
	w := newWorld(t)
	built := w.packageOf(t)
	path := filepath.Join(t.TempDir(), "package.age")

	if err := recovery.Seal(path, recoveryPassphrase, built); err != nil {
		t.Fatalf("seal the package: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat the package: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("package mode = %o, want 0600", info.Mode().Perm())
	}

	opened, err := recovery.Open(path, recoveryPassphrase)
	if err != nil {
		t.Fatalf("open the package: %v", err)
	}
	if opened.SchemaVersion != recovery.SchemaVersion {
		t.Fatalf("schema version = %d, want %d", opened.SchemaVersion, recovery.SchemaVersion)
	}
	if opened.Controller.Fingerprint != built.Controller.Fingerprint || opened.Controller.DNSName != controllerDNSName {
		t.Fatalf("controller = %+v, want %+v", opened.Controller, built.Controller)
	}
	if len(opened.TrustAnchors) != 1 || opened.TrustAnchors[0] != w.identity.RootPEM {
		t.Fatalf("trust anchors = %d, want the single offline root", len(opened.TrustAnchors))
	}
	if !bytes.Equal(opened.Keystore.Sealed, built.Keystore.Sealed) {
		t.Fatal("the sealed keystore did not survive the round trip")
	}
	if opened.Database.Engine != string(store.EnginePostgres) || len(opened.Database.Versions) != len(built.Database.Versions) {
		t.Fatalf("database = %+v, want the recorded manifest", opened.Database)
	}
}

func TestOpenRefusesWrongOrMissingMaterial(t *testing.T) {
	w := newWorld(t)
	path := w.sealedPackage(t, w.packageOf(t))

	if _, err := recovery.Open(path, "another passphrase"); !errors.Is(err, recovery.ErrPassphrase) {
		t.Fatalf("wrong passphrase error = %v, want ErrPassphrase", err)
	}

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the package: %v", err)
	}
	truncated := filepath.Join(t.TempDir(), "package.age")
	if err := os.WriteFile(truncated, source[:len(source)/2], 0o600); err != nil {
		t.Fatalf("write the truncated package: %v", err)
	}
	if _, err := recovery.Open(truncated, recoveryPassphrase); !errors.Is(err, recovery.ErrCorrupt) {
		t.Fatalf("truncated package error = %v, want ErrCorrupt", err)
	}

	corrupt := filepath.Join(t.TempDir(), "package.age")
	if err := os.WriteFile(corrupt, []byte("not an age payload"), 0o600); err != nil {
		t.Fatalf("write the corrupt package: %v", err)
	}
	if _, err := recovery.Open(corrupt, recoveryPassphrase); !errors.Is(err, recovery.ErrCorrupt) {
		t.Fatalf("corrupt package error = %v, want ErrCorrupt", err)
	}

	if _, err := recovery.Open(filepath.Join(t.TempDir(), "absent.age"), recoveryPassphrase); !errors.Is(err, recovery.ErrNotFound) {
		t.Fatalf("missing package error = %v, want ErrNotFound", err)
	}
}

func TestOpenRefusesAnUnknownSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "package.age")
	keystoretest.SealDocument(t, path, recoveryPassphrase, map[string]any{"schema_version": recovery.SchemaVersion + 1})

	if _, err := recovery.Open(path, recoveryPassphrase); !errors.Is(err, recovery.ErrSchemaVersion) {
		t.Fatalf("unknown schema version error = %v, want ErrSchemaVersion", err)
	}
}

func TestEncodeRefusesAnUnknownSchemaVersion(t *testing.T) {
	if _, err := recovery.Encode(recovery.Package{SchemaVersion: recovery.SchemaVersion + 1}); !errors.Is(err, recovery.ErrSchemaVersion) {
		t.Fatalf("encode error = %v, want ErrSchemaVersion", err)
	}
}

func TestDecryptRefusesAnUnsetPassphrase(t *testing.T) {
	if _, err := recovery.Decrypt([]byte("payload"), ""); !errors.Is(err, recovery.ErrPassphraseMissing) {
		t.Fatalf("missing passphrase error = %v, want ErrPassphraseMissing", err)
	}
}

func TestThePackageFormatCarriesNoIdentityOrPolicySnapshot(t *testing.T) {
	w := newWorld(t)
	path := w.sealedPackage(t, w.packageOf(t))

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the package: %v", err)
	}
	plaintext, err := recovery.Decrypt(source, recoveryPassphrase)
	if err != nil {
		t.Fatalf("decrypt the package: %v", err)
	}

	var document map[string]any
	if err := json.Unmarshal(plaintext, &document); err != nil {
		t.Fatalf("decode the package payload: %v", err)
	}
	requireNoAuthorityKeys(t, document, "")

	for _, marker := range []string{"PRIVATE KEY", "BEGIN CERTIFICATE REQUEST"} {
		if bytes.Contains(plaintext, []byte(marker)) {
			t.Fatalf("the package carries %q in plaintext", marker)
		}
	}
}

var authorityKeys = []string{
	"identity", "identities", "grant", "grants", "session", "sessions",
	"token", "tokens", "bearer", "bootstrap", "password", "secret", "policy", "user", "username",
}

func requireNoAuthorityKeys(t *testing.T, value any, path string) {
	t.Helper()

	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			for _, forbidden := range authorityKeys {
				if key == forbidden {
					t.Fatalf("the package carries the %q field at %s", forbidden, joinPath(path, key))
				}
			}
			requireNoAuthorityKeys(t, child, joinPath(path, key))
		}
	case []any:
		for _, child := range typed {
			requireNoAuthorityKeys(t, child, path)
		}
	}
}

func joinPath(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}
