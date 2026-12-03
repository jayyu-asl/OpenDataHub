package recovery_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore/keystoretest"
	"github.com/jayyu-asl/OpenDataHub/internal/recovery"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	recoveryPassphrase = "a recovery passphrase only the operator holds"
	keystorePassphrase = "a keystore passphrase only the operator holds"
	controllerDNSName  = "controller.example.test"
	hour               = time.Hour
)

type world struct {
	dir      string
	root     keystoretest.Material
	identity keystore.Identity
	path     string
}

func newWorld(t *testing.T) *world {
	t.Helper()

	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, controllerDNSName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	identity := keystoretest.Identity(t, intermediate, root, controllerDNSName)

	directory := t.TempDir()
	path := filepath.Join(directory, "controller.age")
	keystoretest.Seal(t, path, keystorePassphrase, identity)

	return &world{dir: directory, root: root, identity: identity, path: path}
}

func (w *world) fingerprint(t *testing.T) string {
	t.Helper()

	fingerprint, err := w.identity.Fingerprint()
	if err != nil {
		t.Fatalf("fingerprint the fixture identity: %v", err)
	}
	return fingerprint
}

func (w *world) sealed(t *testing.T) []byte {
	t.Helper()

	sealed, err := os.ReadFile(w.path)
	if err != nil {
		t.Fatalf("read the fixture keystore: %v", err)
	}
	return sealed
}

func (w *world) packageOf(t *testing.T) recovery.Package {
	t.Helper()

	return recovery.Package{
		SchemaVersion: recovery.SchemaVersion,
		CreatedAt:     time.Now().UTC(),
		Controller: recovery.Controller{
			DNSName:     w.identity.DNSName,
			Fingerprint: w.fingerprint(t),
			ChainPEM:    w.identity.ChainPEM(),
		},
		TrustAnchors: []string{w.identity.RootPEM},
		Keystore:     recovery.Keystore{Path: w.path, Sealed: w.sealed(t)},
		Database:     recovery.Database{Engine: string(store.EnginePostgres), Versions: embeddedVersions(store.EnginePostgres)},
		Operations:   recovery.Operations{GeneratedAt: time.Now().UTC()},
	}
}

func (w *world) sealedPackage(t *testing.T, pkg recovery.Package) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "package.age")
	keystoretest.SealDocument(t, path, recoveryPassphrase, pkg)
	return path
}

func embeddedVersions(engine store.Engine) []recovery.Version {
	migrations := store.SchemaMigrations(engine)
	versions := make([]recovery.Version, 0, len(migrations))
	for _, migration := range migrations {
		versions = append(versions, recovery.Version{Version: migration.Version, Checksum: store.MigrationChecksum(migration)})
	}
	return versions
}

func customerRoot(t *testing.T) keystoretest.Material {
	t.Helper()

	now := time.Now().UTC()
	return keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(5, 0, 0))
}

func nowUTC() time.Time {
	return time.Now().UTC()
}
