package recovery_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/recovery"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

func TestVerifyDatabaseMatchesTheEmbeddedMigrationSet(t *testing.T) {
	for _, engine := range []store.Engine{store.EnginePostgres, store.EngineMySQL} {
		t.Run(string(engine), func(t *testing.T) {
			w := newWorld(t)
			dump := writeDump(t, "a native dump of the management database")
			pkg := w.packageOf(t)
			pkg.Database = recovery.Database{
				Engine:   string(engine),
				Versions: embeddedVersions(engine),
				Backup:   &recovery.Backup{Path: dump, SHA256: digestOf(t, dump), Bytes: int64(len("a native dump of the management database"))},
			}
			path := w.sealedPackage(t, pkg)

			result, err := recovery.VerifyDatabase(context.Background(), recovery.DatabaseOptions{
				PackagePath:        path,
				BackupPath:         dump,
				RecoveryPassphrase: recoveryPassphrase,
			})
			if err != nil {
				t.Fatalf("verify the database: %v", err)
			}
			if result.Engine != engine || len(result.Versions) != len(embeddedVersions(engine)) {
				t.Fatalf("result = %+v, want the %s manifest", result, engine)
			}
			if result.Backup == nil || result.Backup.SHA256 != digestOf(t, dump) {
				t.Fatalf("backup = %+v, want the verified dump", result.Backup)
			}

			restore := strings.Join(result.Restore, "\n")
			native := "pg_restore"
			if engine == store.EngineMySQL {
				native = "mysql -h <host>"
			}
			if !strings.Contains(restore, native) {
				t.Fatalf("restore steps = %q, want the %s native commands", restore, engine)
			}
			if !strings.Contains(restore, dump) {
				t.Fatalf("restore steps = %q, want the verified dump path", restore)
			}
			if len(result.Checks) == 0 {
				t.Fatal("the result carries no post-restore startup check")
			}
		})
	}
}

func TestVerifyDatabaseRefusesMaterialItCannotTrust(t *testing.T) {
	w := newWorld(t)
	dump := writeDump(t, "a native dump of the management database")
	other := writeDump(t, "a different dump")

	withChecksum := func(mutate func(versions []recovery.Version) []recovery.Version) recovery.Database {
		return recovery.Database{Engine: string(store.EnginePostgres), Versions: mutate(embeddedVersions(store.EnginePostgres))}
	}

	cases := []struct {
		name   string
		update recovery.Database
		backup string
		want   error
	}{
		{
			name:   "unknown engine",
			update: recovery.Database{Engine: "sqlite", Versions: embeddedVersions(store.EnginePostgres)},
			want:   recovery.ErrDatabaseEngine,
		},
		{
			name: "missing version",
			update: withChecksum(func(versions []recovery.Version) []recovery.Version {
				return versions[1:]
			}),
			want: recovery.ErrDatabaseVersions,
		},
		{
			name: "unexpected version",
			update: withChecksum(func(versions []recovery.Version) []recovery.Version {
				return append(versions, recovery.Version{Version: "9999", Checksum: versions[0].Checksum})
			}),
			want: recovery.ErrDatabaseVersions,
		},
		{
			name: "duplicate version",
			update: withChecksum(func(versions []recovery.Version) []recovery.Version {
				return append(versions, versions[0])
			}),
			want: recovery.ErrDatabaseVersions,
		},
		{
			name: "checksum mismatch",
			update: withChecksum(func(versions []recovery.Version) []recovery.Version {
				versions[len(versions)-1].Checksum = strings.Repeat("0", 64)
				return versions
			}),
			want: recovery.ErrDatabaseChecksum,
		},
		{
			name:   "records a backup that was not supplied",
			update: recovery.Database{Engine: string(store.EnginePostgres), Versions: embeddedVersions(store.EnginePostgres), Backup: &recovery.Backup{Path: dump, SHA256: digestOf(t, dump), Bytes: 39}},
			want:   recovery.ErrBackupMissing,
		},
		{
			name:   "supplied dump that the package does not record",
			update: recovery.Database{Engine: string(store.EnginePostgres), Versions: embeddedVersions(store.EnginePostgres)},
			backup: dump,
			want:   recovery.ErrBackupUnknown,
		},
		{
			name:   "dump that does not match",
			update: recovery.Database{Engine: string(store.EnginePostgres), Versions: embeddedVersions(store.EnginePostgres), Backup: &recovery.Backup{Path: dump, SHA256: digestOf(t, dump), Bytes: 39}},
			backup: other,
			want:   recovery.ErrBackupMismatch,
		},
		{
			name:   "dump file that is missing",
			update: recovery.Database{Engine: string(store.EnginePostgres), Versions: embeddedVersions(store.EnginePostgres), Backup: &recovery.Backup{Path: dump, SHA256: digestOf(t, dump), Bytes: 39}},
			backup: filepath.Join(t.TempDir(), "absent.dump"),
			want:   recovery.ErrBackupMissing,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			pkg := w.packageOf(t)
			pkg.Database = testCase.update
			path := w.sealedPackage(t, pkg)

			_, err := recovery.VerifyDatabase(context.Background(), recovery.DatabaseOptions{
				PackagePath:        path,
				BackupPath:         testCase.backup,
				RecoveryPassphrase: recoveryPassphrase,
			})
			if !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func TestVerifyDatabaseAcceptsAPackageWithoutABackup(t *testing.T) {
	w := newWorld(t)
	pkg := w.packageOf(t)
	pkg.Database = recovery.Database{Engine: string(store.EngineMySQL), Versions: embeddedVersions(store.EngineMySQL)}
	path := w.sealedPackage(t, pkg)

	result, err := recovery.VerifyDatabase(context.Background(), recovery.DatabaseOptions{
		PackagePath:        path,
		RecoveryPassphrase: recoveryPassphrase,
	})
	if err != nil {
		t.Fatalf("verify the database: %v", err)
	}
	if result.Backup != nil {
		t.Fatalf("backup = %+v, want no backup", result.Backup)
	}
	if !strings.Contains(strings.Join(result.Restore, "\n"), "mysql -h <host>") {
		t.Fatalf("restore steps = %v, want the mysql native commands", result.Restore)
	}
}

func writeDump(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "management.dump")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write the dump: %v", err)
	}
	return path
}

func digestOf(t *testing.T, path string) string {
	t.Helper()

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the dump: %v", err)
	}
	digest := sha256.Sum256(source)
	return hex.EncodeToString(digest[:])
}
