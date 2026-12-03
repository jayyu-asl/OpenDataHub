package recovery_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/recovery"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	revokedUsername = "revoked-administrator@example.test"
	revokedToken    = "a bearer token that must not travel"
)

func TestExportRecordsTheKeystoreTheLedgerAndTheOperationsOnly(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		db := database.Open(t)
		migrate(t, db)

		w := newWorld(t)
		configPath := writeManagerConfig(t, w, database)
		seedOperationTables(t, db)
		seedRevokedAuthority(t, db)

		dump := writeDump(t, "a native dump of the management database")
		packagePath := filepath.Join(t.TempDir(), "package.age")

		exported, err := recovery.Export(context.Background(), recovery.ExportOptions{
			ConfigPath:         configPath,
			PackagePath:        packagePath,
			BackupPath:         dump,
			KeystorePassphrase: keystorePassphrase,
			RecoveryPassphrase: recoveryPassphrase,
		})
		if err != nil {
			t.Fatalf("export: %v", err)
		}

		if exported.Controller.DNSName != controllerDNSName || exported.Controller.Fingerprint != w.fingerprint(t) {
			t.Fatalf("controller = %+v, want the fixture identity", exported.Controller)
		}
		if len(exported.TrustAnchors) != 1 || !bytes.Equal([]byte(exported.TrustAnchors[0]), []byte(w.identity.RootPEM)) {
			t.Fatalf("trust anchors = %d, want the offline root", len(exported.TrustAnchors))
		}
		if !bytes.Equal(exported.Keystore.Sealed, w.sealed(t)) {
			t.Fatal("the package does not carry the sealed keystore")
		}

		if exported.Database.Engine != string(db.Engine()) {
			t.Fatalf("engine = %s, want %s", exported.Database.Engine, db.Engine())
		}
		applied, err := store.Ledger(context.Background(), db)
		if err != nil {
			t.Fatalf("read the ledger: %v", err)
		}
		if len(exported.Database.Versions) != len(applied) {
			t.Fatalf("versions = %d, want the %d applied", len(exported.Database.Versions), len(applied))
		}
		for index, version := range exported.Database.Versions {
			if version.Version != applied[index].Version || version.Checksum != applied[index].Checksum {
				t.Fatalf("version %d = %+v, want %+v", index, version, applied[index])
			}
		}
		if exported.Database.Backup == nil || exported.Database.Backup.SHA256 != digestOf(t, dump) {
			t.Fatalf("backup = %+v, want the dump digest", exported.Database.Backup)
		}

		if got := intentIDs(exported.Operations.Unresolved); !equalStrings(got, []string{"intent-unresolved", "intent-cancelling"}) {
			t.Fatalf("unresolved = %v, want the two open intents oldest lease first", got)
		}
		if got := staleIDs(exported.Operations.StaleOwnership); !equalStrings(got, []string{"intent-unresolved", "intent-claimed"}) {
			t.Fatalf("stale ownership = %v, want the expired leases", got)
		}
		if exported.Operations.GeneratedAt.IsZero() {
			t.Fatal("the operations export carries no generated_at")
		}

		plaintext := plaintext(t, packagePath)
		for _, marker := range []string{revokedUsername, revokedToken, "argon2id", "PRIVATE KEY"} {
			if bytes.Contains(plaintext, []byte(marker)) {
				t.Fatalf("the package carries %q", marker)
			}
		}
	})
}

func TestExportRefusesAnEmptySchemaLedger(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		w := newWorld(t)
		if err := database.Open(t).SQL().PingContext(context.Background()); err != nil {
			t.Fatalf("open the database: %v", err)
		}
		configPath := writeManagerConfig(t, w, database)

		_, err := recovery.Export(context.Background(), recovery.ExportOptions{
			ConfigPath:         configPath,
			PackagePath:        filepath.Join(t.TempDir(), "package.age"),
			KeystorePassphrase: keystorePassphrase,
			RecoveryPassphrase: recoveryPassphrase,
		})
		if err == nil {
			t.Fatal("export accepted a database without a schema ledger")
		}
	})
}

func writeManagerConfig(t *testing.T, w *world, database storetest.Database) string {
	t.Helper()

	body := fmt.Sprintf("listen: \"127.0.0.1:18443\"\nstate_dir: %q\ndatabase:\n  dsn: %q\nhost_contract:\n  path: %q\nkeystore:\n  path: %q\ncontroller:\n  dns_name: %q\nagent:\n  listen: \"127.0.0.1:18444\"\n",
		w.dir, database.DSN, filepath.Join(w.dir, "host-contract.json"), w.path, controllerDNSName)

	manifest := []byte(`{"schema_version":1,"os_id":"rhel","os_version":"9.4",` +
		`"principals":{"install":{"name":"odh-install","uid":900},"agent":{"name":"odh-agent","uid":901}},` +
		`"paths":{"data":{"path":"` + w.dir + `","owner":"odh-agent","mode":"0750"},` +
		`"config":{"path":"` + w.dir + `","owner":"odh-agent","mode":"0750"},` +
		`"log":{"path":"` + w.dir + `","owner":"odh-agent","mode":"0750"},` +
		`"state":{"path":"` + w.dir + `","owner":"odh-agent","mode":"0750"}}}`)
	if err := os.WriteFile(filepath.Join(w.dir, "host-contract.json"), manifest, 0o600); err != nil {
		t.Fatalf("write the host contract: %v", err)
	}

	path := filepath.Join(w.dir, "odh.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write the manager config: %v", err)
	}
	return path
}

func seedOperationTables(t *testing.T, db *store.DB) {
	t.Helper()

	now := time.Now().UTC()

	exec(t, db, "INSERT INTO operation (operation_id, idempotency_key, kind, scope, plan_digest, plan_snapshot, state, requested_by, controller_epoch)"+
		" VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		"op-1", "key-1", "restart", "cluster-a", "digest", "{}", "running", "operator@example.test", 1)
	exec(t, db, "INSERT INTO operation_step (step_id, operation_id, ordinal, name, state, depends_on) VALUES (?, ?, ?, ?, ?, ?)",
		"step-1", "op-1", 1, "restart", "running", "[]")

	exec(t, db, "INSERT INTO target_intent (intent_id, step_id, target_ref, desired_state, success_probe, effect_class, state, fence, holder, lease_expires_at)"+
		" VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		"intent-unresolved", "step-1", "svc/host-a/0", "running", "unit_active", "observe_first", "unresolved", 2, "agent-1", now.Add(-20*time.Minute))
	exec(t, db, "INSERT INTO target_intent (intent_id, step_id, target_ref, desired_state, success_probe, effect_class, state, fence)"+
		" VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		"intent-cancelling", "step-1", "svc/host-b/0", "stopped", "unit_inactive", "non_retryable", "cancelling", 1)
	exec(t, db, "INSERT INTO target_intent (intent_id, step_id, target_ref, desired_state, success_probe, effect_class, state, fence, holder, lease_expires_at)"+
		" VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		"intent-claimed", "step-1", "svc/host-c/0", "running", "unit_active", "safely_retransmittable", "claimed", 3, "agent-2", now.Add(-5*time.Minute))
}

func seedRevokedAuthority(t *testing.T, db *store.DB) {
	t.Helper()

	exec(t, db, "INSERT INTO identity (identity_id, username, password_hash, display_name, disabled_at) VALUES (?, ?, ?, ?, ?)",
		"identity-1", revokedUsername, "$argon2id$v=19$m=65536,t=1,p=4$c2FsdA$aGFzaA", "Revoked", time.Now().UTC())
	exec(t, db, "INSERT INTO identity_grant (identity_id, scope, verb, object) VALUES (?, ?, ?, ?)",
		"identity-1", "*", "restart", "service")
	exec(t, db, "INSERT INTO bearer_token (token_id, identity_id, name, token_hash, revoked_at) VALUES (?, ?, ?, ?, ?)",
		"token-1", "identity-1", revokedToken, "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", time.Now().UTC())
}

func migrate(t *testing.T, db *store.DB) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := store.Migrate(ctx, db); err != nil {
		t.Fatalf("migrate the database: %v", err)
	}
}

func exec(t *testing.T, db *store.DB, statement string, arguments ...any) {
	t.Helper()

	if _, err := db.SQL().ExecContext(context.Background(), db.Rebind(statement), arguments...); err != nil {
		t.Fatalf("seed with %q: %v", statement, err)
	}
}

func plaintext(t *testing.T, path string) []byte {
	t.Helper()

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the package: %v", err)
	}
	payload, err := recovery.Decrypt(source, recoveryPassphrase)
	if err != nil {
		t.Fatalf("decrypt the package: %v", err)
	}
	return payload
}
