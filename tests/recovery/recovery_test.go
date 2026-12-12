package recovery_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/coveragetest"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore/keystoretest"
	"github.com/jayyu-asl/OpenDataHub/internal/recovery"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	controllerDNSName  = "controller.example.test"
	keystorePassphrase = "a keystore passphrase only the operator holds"
	recoveryPassphrase = "a recovery passphrase only the operator holds"
)

func TestTheOfflineCommandsRunWithoutAManagerOrTheDatabase(t *testing.T) {
	odh := buildODH(t)

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		db := database.Open(t)
		migrate(t, db)
		w := newWorld(t, database.DSN)
		seedOperations(t, db)

		seedRevokedAuthority(t, db)
		dump := writeDump(t, "a native dump of the management database")
		if stdout, stderr, err := w.run(odh, "recover", "export", "--config", w.configPath, "--package", w.packagePath, "--backup", dump); err != nil {
			t.Fatalf("recover export: %v\n%s", err, stderr)
		} else if !strings.Contains(stdout, "versions:") || !strings.Contains(stdout, "unresolved: 2") {
			t.Fatalf("recover export output = %s", stdout)
		}

		ledgerRows := countRows(t, db, "SELECT count(*) FROM schema_migration")
		intentRows := countRows(t, db, "SELECT count(*) FROM target_intent")
		authorityRows := map[string]int{}
		for _, table := range []string{"identity", "identity_grant", "session", "bearer_token", "bootstrap_token"} {
			authorityRows[table] = countRows(t, db, "SELECT count(*) FROM "+table)
		}
		packageDigest := fileDigest(t, w.packagePath)

		restored := filepath.Join(t.TempDir(), "restored.age")
		outputs := map[string]string{}
		for _, command := range []struct {
			name string
			args []string
		}{
			{name: "trust", args: []string{"recover", "trust", "--package", w.packagePath, "--keystore", w.keystorePath}},
			{name: "keystore", args: []string{"recover", "keystore", "--package", w.packagePath, "--out", restored}},
			{name: "db", args: []string{"recover", "db", "--package", w.packagePath, "--backup", dump}},
			{name: "reconcile", args: []string{"reconcile", "--package", w.packagePath}},
		} {
			stdout, stderr, err := w.runOffline(odh, command.args...)
			if err != nil {
				t.Fatalf("%s: %v\n%s", command.name, err, stderr)
			}
			outputs[command.name] = stdout
		}

		if !strings.Contains(outputs["trust"], "admitted: 0") {
			t.Fatalf("recover trust output = %s", outputs["trust"])
		}
		if !strings.Contains(outputs["keystore"], "keystore: "+restored) {
			t.Fatalf("recover keystore output = %s", outputs["keystore"])
		}
		if info, err := os.Stat(restored); err != nil {
			t.Fatalf("stat the restored keystore: %v", err)
		} else if info.Mode().Perm() != 0o600 {
			t.Fatalf("restored keystore mode = %o, want 0600", info.Mode().Perm())
		}
		if _, _, err := w.runOffline(odh, "recover", "keystore", "--package", w.packagePath, "--out", restored); err != nil {
			t.Fatalf("the restored keystore does not open: %v", err)
		}
		if _, err := keystore.Open(context.Background(), restored, keystorePassphrase); err != nil {
			t.Fatalf("open the restored keystore: %v", err)
		}

		restore := outputs["db"]
		native := "pg_restore"
		if database.Engine == store.EngineMySQL {
			native = "mysql -h <host>"
		}
		if !strings.Contains(restore, native) || !strings.Contains(restore, "startup_checks:") {
			t.Fatalf("recover db output = %s", restore)
		}

		reconcile := outputs["reconcile"]
		if !strings.Contains(reconcile, "unresolved: 2") || !strings.Contains(reconcile, "stale_ownership: 2") {
			t.Fatalf("reconcile output = %s", reconcile)
		}
		if !strings.Contains(reconcile, "mutations: none") {
			t.Fatalf("reconcile output = %s", reconcile)
		}
		if strings.Index(reconcile, "intent=intent-early") > strings.Index(reconcile, "intent=intent-nolease") {
			t.Fatalf("reconcile output does not list the oldest lease first:\n%s", reconcile)
		}

		if got := countRows(t, db, "SELECT count(*) FROM schema_migration"); got != ledgerRows {
			t.Fatalf("schema_migration rows = %d, want %d", got, ledgerRows)
		}
		if got := countRows(t, db, "SELECT count(*) FROM target_intent"); got != intentRows {
			t.Fatalf("target_intent rows = %d, want %d", got, intentRows)
		}
		if got := fileDigest(t, w.packagePath); got != packageDigest {
			t.Fatal("the offline commands rewrote the package")
		}
		for table, want := range authorityRows {
			if got := countRows(t, db, "SELECT count(*) FROM "+table); got != want {
				t.Fatalf("%s rows = %d, want %d: recovery created authority", table, got, want)
			}
		}
	})
}

func TestTheOfflineCommandsRefuseUntrustworthyMaterial(t *testing.T) {
	odh := buildODH(t)
	w := newWorld(t, "")

	staleRoot := keystoretest.Root(t, nowUTC().Add(-time.Hour), nowUTC().AddDate(10, 0, 0))
	first := keystoretest.Intermediate(t, staleRoot, controllerDNSName, nowUTC().Add(-time.Hour), nowUTC().AddDate(2, 0, 0))
	second := keystoretest.Intermediate(t, staleRoot, controllerDNSName, nowUTC().Add(-time.Hour), nowUTC().AddDate(2, 0, 0))
	rotated := keystoretest.IdentityWithGenerations(t, staleRoot, controllerDNSName,
		keystoretest.Generation(t, first, 1, false),
		keystoretest.Generation(t, second, 2, true))
	rotatedPath := filepath.Join(t.TempDir(), "rotated.age")
	keystoretest.Seal(t, rotatedPath, keystorePassphrase, rotated)
	stalePackage := w.packageWith(t, recovery.Controller{
		DNSName:     controllerDNSName,
		Fingerprint: keystore.Fingerprint(first.Certificate),
		ChainPEM: []string{
			string(keystoretest.CertificatePEM(first.Certificate)),
			string(keystoretest.CertificatePEM(staleRoot.Certificate)),
		},
	}, string(keystoretest.CertificatePEM(staleRoot.Certificate)))

	truncated := w.packageOf(t)
	truncated.Keystore.Sealed = truncated.Keystore.Sealed[:len(truncated.Keystore.Sealed)/2]

	unknownVersion := filepath.Join(t.TempDir(), "package.age")
	keystoretest.SealDocument(t, unknownVersion, recoveryPassphrase, map[string]any{"schema_version": recovery.SchemaVersion + 1})

	corrupt := filepath.Join(t.TempDir(), "corrupt.age")
	if err := os.WriteFile(corrupt, []byte("not an age payload"), 0o600); err != nil {
		t.Fatalf("write the corrupt package: %v", err)
	}

	missingVersion := w.packageOf(t)
	missingVersion.Database.Versions = missingVersion.Database.Versions[1:]

	badChecksum := w.packageOf(t)
	badChecksum.Database.Versions[len(badChecksum.Database.Versions)-1].Checksum = strings.Repeat("0", 64)

	unknownEngine := w.packageOf(t)
	unknownEngine.Database.Engine = "sqlite"

	recorded := w.packageOf(t)
	recorded.Database.Backup = &recovery.Backup{Path: "/var/backups/management.dump", SHA256: strings.Repeat("a", 64), Bytes: 4096}

	staleOperations := w.packageOf(t)
	staleOperations.Operations = recovery.Operations{GeneratedAt: nowUTC().Add(-recovery.MaxOperationsAge - time.Hour)}

	cases := []struct {
		name     string
		command  []string
		env      map[string]string
		expected []string
	}{
		{
			name:     "corrupt package",
			command:  []string{"recover", "trust", "--package", corrupt},
			expected: []string{"recovery package", "not readable"},
		},
		{
			name:     "corrupt package for reconcile",
			command:  []string{"reconcile", "--package", corrupt},
			expected: []string{"recovery package", "not readable"},
		},
		{
			name:     "wrong recovery passphrase",
			command:  []string{"reconcile", "--package", w.sealedPackage(t, w.packageOf(t))},
			env:      map[string]string{recovery.EnvRecoveryPassphrase: "another recovery passphrase"},
			expected: []string{"recovery package", "passphrase"},
		},
		{
			name:     "unknown schema version",
			command:  []string{"recover", "db", "--package", unknownVersion},
			expected: []string{"recovery package", "unsupported schema version"},
		},
		{
			name:     "truncated sealed keystore",
			command:  []string{"recover", "keystore", "--package", w.sealedPackage(t, truncated), "--out", filepath.Join(t.TempDir(), "out.age")},
			expected: []string{"recovery package", "sealed keystore"},
		},
		{
			name:     "wrong keystore passphrase",
			command:  []string{"recover", "keystore", "--package", w.sealedPackage(t, w.packageOf(t)), "--out", filepath.Join(t.TempDir(), "out.age")},
			env:      map[string]string{"ODH_KEYSTORE_PASSPHRASE": "another keystore passphrase"},
			expected: []string{"recovery package", "sealed keystore"},
		},
		{
			name:     "stale controller chain",
			command:  []string{"recover", "trust", "--package", stalePackage, "--keystore", rotatedPath},
			expected: []string{"recovery package", "older than the keystore"},
		},
		{
			name:     "unknown database engine",
			command:  []string{"recover", "db", "--package", w.sealedPackage(t, unknownEngine)},
			expected: []string{"recovery package", "database engine"},
		},
		{
			name:     "version parity mismatch",
			command:  []string{"recover", "db", "--package", w.sealedPackage(t, missingVersion)},
			expected: []string{"recovery package", "schema versions"},
		},
		{
			name:     "checksum mismatch",
			command:  []string{"recover", "db", "--package", w.sealedPackage(t, badChecksum)},
			expected: []string{"recovery package", "schema checksum"},
		},
		{
			name:     "missing backup file",
			command:  []string{"recover", "db", "--package", w.sealedPackage(t, recorded)},
			expected: []string{"recovery package", "backup"},
		},
		{
			name:     "absent backup file",
			command:  []string{"recover", "db", "--package", w.sealedPackage(t, recorded), "--backup", filepath.Join(t.TempDir(), "absent.dump")},
			expected: []string{"recovery package", "backup file is missing"},
		},
		{
			name:     "stale operations export",
			command:  []string{"reconcile", "--package", w.sealedPackage(t, staleOperations)},
			expected: []string{"recovery package", "operations export is stale"},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			overrides := map[string]string{"ODH_DATABASE_DSN": closedDSN()}
			for key, value := range testCase.env {
				overrides[key] = value
			}
			_, stderr, err := w.runWith(odh, overrides, testCase.command...)
			if err == nil {
				t.Fatalf("%s succeeded, want a refusal", strings.Join(testCase.command, " "))
			}
			for _, expected := range testCase.expected {
				if !strings.Contains(stderr, expected) {
					t.Fatalf("stderr = %q, want %q", stderr, expected)
				}
			}
		})
	}
}

type world struct {
	t            *testing.T
	dir          string
	identity     keystore.Identity
	keystorePath string
	configPath   string
	packagePath  string
}

func newWorld(t *testing.T, dsn string) *world {
	t.Helper()

	now := nowUTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, controllerDNSName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	identity := keystoretest.Identity(t, intermediate, root, controllerDNSName)

	directory := t.TempDir()
	keystorePath := filepath.Join(directory, "controller.age")
	keystoretest.Seal(t, keystorePath, keystorePassphrase, identity)

	fixture := &world{
		t:            t,
		dir:          directory,
		identity:     identity,
		keystorePath: keystorePath,
		configPath:   filepath.Join(directory, "odh.yaml"),
		packagePath:  filepath.Join(directory, "package.age"),
	}
	if dsn != "" {
		fixture.writeConfig(t, dsn)
	}
	return fixture
}

func (w *world) writeConfig(t *testing.T, dsn string) {
	t.Helper()

	body := fmt.Sprintf("listen: \"127.0.0.1:18443\"\nstate_dir: %q\ndatabase:\n  dsn: %q\nkeystore:\n  path: %q\ncontroller:\n  dns_name: %q\nagent:\n  listen: \"127.0.0.1:18444\"\n",
		w.dir, dsn, w.keystorePath, controllerDNSName)
	if err := os.WriteFile(w.configPath, []byte(body), 0o600); err != nil {
		t.Fatalf("write the manager config: %v", err)
	}
}

func (w *world) fingerprint(t *testing.T) string {
	t.Helper()

	fingerprint, err := w.identity.Fingerprint()
	if err != nil {
		t.Fatalf("fingerprint the identity: %v", err)
	}
	return fingerprint
}

func (w *world) packageOf(t *testing.T) recovery.Package {
	t.Helper()

	sealed, err := os.ReadFile(w.keystorePath)
	if err != nil {
		t.Fatalf("read the keystore: %v", err)
	}
	return recovery.Package{
		SchemaVersion: recovery.SchemaVersion,
		CreatedAt:     nowUTC(),
		Controller: recovery.Controller{
			DNSName:     controllerDNSName,
			Fingerprint: w.fingerprint(t),
			ChainPEM:    w.identity.ChainPEM(),
		},
		TrustAnchors: []string{w.identity.RootPEM},
		Keystore:     recovery.Keystore{Path: w.keystorePath, Sealed: sealed},
		Database:     recovery.Database{Engine: string(store.EnginePostgres), Versions: embeddedVersions(store.EnginePostgres)},
		Operations:   recovery.Operations{GeneratedAt: nowUTC()},
	}
}

func (w *world) packageWith(t *testing.T, controller recovery.Controller, anchor string) string {
	t.Helper()

	pkg := w.packageOf(t)
	pkg.Controller = controller
	pkg.TrustAnchors = []string{anchor}
	return w.sealedPackage(t, pkg)
}

func (w *world) sealedPackage(t *testing.T, pkg recovery.Package) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "package.age")
	keystoretest.SealDocument(t, path, recoveryPassphrase, pkg)
	return path
}

func (w *world) run(binary string, arguments ...string) (string, string, error) {
	return w.runWith(binary, nil, arguments...)
}

func (w *world) runOffline(binary string, arguments ...string) (string, string, error) {
	return w.runWith(binary, map[string]string{"ODH_DATABASE_DSN": closedDSN()}, arguments...)
}

func (w *world) runWith(binary string, overrides map[string]string, arguments ...string) (string, string, error) {
	command := exec.Command(binary, arguments...)
	command.Env = coveragetest.Environment(w.t, append(os.Environ(),
		"ODH_KEYSTORE_PASSPHRASE="+keystorePassphrase,
		recovery.EnvRecoveryPassphrase+"="+recoveryPassphrase,
	))
	for key, value := range overrides {
		replaced := false
		for index, entry := range command.Env {
			if strings.HasPrefix(entry, key+"=") {
				command.Env[index] = key + "=" + value
				replaced = true
			}
		}
		if !replaced {
			command.Env = append(command.Env, key+"="+value)
		}
	}

	var stdout, stderr strings.Builder
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	return stdout.String(), stderr.String(), err
}

func closedDSN() string {
	return fmt.Sprintf("postgres://odh:odh@127.0.0.1:%d/odh?sslmode=disable", closedPort())
}

func closedPort() int {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 1
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port
}

func seedRevokedAuthority(t *testing.T, db *store.DB) {
	t.Helper()

	insertRow(t, db, "INSERT INTO identity (identity_id, username, password_hash, display_name, disabled_at) VALUES (?, ?, ?, ?, ?)",
		"identity-1", "revoked-administrator@example.test", "$argon2id$v=19$m=65536,t=1,p=4$c2FsdA$aGFzaA", "Revoked", nowUTC())
	insertRow(t, db, "INSERT INTO identity_grant (identity_id, scope, verb, object) VALUES (?, ?, ?, ?)",
		"identity-1", "*", "restart", "service")
	insertRow(t, db, "INSERT INTO bearer_token (token_id, identity_id, name, token_hash, revoked_at) VALUES (?, ?, ?, ?, ?)",
		"token-1", "identity-1", "a revoked token", strings.Repeat("ab", 32), nowUTC())
}

func seedOperations(t *testing.T, db *store.DB) {
	t.Helper()

	now := nowUTC()
	statement := "INSERT INTO operation (operation_id, idempotency_key, kind, scope, plan_digest, plan_snapshot, state, requested_by, controller_epoch)" +
		" VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)"
	insertRow(t, db, statement, "op-1", "key-1", "restart", "cluster-a", "digest", "{}", "running", "operator@example.test", 1)
	insertRow(t, db, "INSERT INTO operation_step (step_id, operation_id, ordinal, name, state, depends_on) VALUES (?, ?, ?, ?, ?, ?)",
		"step-1", "op-1", 1, "restart", "running", "[]")

	intents := []struct {
		id    string
		ref   string
		state string
		probe string
		lease time.Time
	}{
		{id: "intent-early", ref: "svc/host-a/0", state: "unresolved", probe: "unit_active", lease: now.Add(-30 * time.Minute)},
		{id: "intent-nolease", ref: "svc/host-b/0", state: "cancelling", probe: "unit_inactive", lease: time.Time{}},
		{id: "intent-claimed", ref: "svc/host-c/0", state: "claimed", probe: "unit_active", lease: now.Add(-10 * time.Minute)},
	}
	for _, intent := range intents {
		if intent.lease.IsZero() {
			insertRow(t, db, "INSERT INTO target_intent (intent_id, step_id, target_ref, desired_state, success_probe, effect_class, state, fence)"+
				" VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
				intent.id, "step-1", intent.ref, "running", intent.probe, "observe_first", intent.state, 1)
			continue
		}
		insertRow(t, db, "INSERT INTO target_intent (intent_id, step_id, target_ref, desired_state, success_probe, effect_class, state, fence, holder, lease_expires_at)"+
			" VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			intent.id, "step-1", intent.ref, "running", intent.probe, "observe_first", intent.state, 2, "agent-1", intent.lease)
	}
}

func migrate(t *testing.T, db *store.DB) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := store.Migrate(ctx, db); err != nil {
		t.Fatalf("migrate the database: %v", err)
	}
}

func insertRow(t *testing.T, db *store.DB, statement string, arguments ...any) {
	t.Helper()

	if _, err := db.SQL().ExecContext(context.Background(), db.Rebind(statement), arguments...); err != nil {
		t.Fatalf("seed with %q: %v", statement, err)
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

func fileDigest(t *testing.T, path string) string {
	t.Helper()

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	digest := sha256.Sum256(source)
	return hex.EncodeToString(digest[:])
}

func countRows(t *testing.T, db *store.DB, query string) int {
	t.Helper()

	var found int
	if err := db.SQL().QueryRowContext(context.Background(), query).Scan(&found); err != nil {
		t.Fatalf("count with %q: %v", query, err)
	}
	return found
}

func embeddedVersions(engine store.Engine) []recovery.Version {
	migrations := store.SchemaMigrations(engine)
	versions := make([]recovery.Version, 0, len(migrations))
	for _, migration := range migrations {
		versions = append(versions, recovery.Version{Version: migration.Version, Checksum: store.MigrationChecksum(migration)})
	}
	return versions
}

func nowUTC() time.Time {
	return time.Now().UTC()
}

func buildODH(t *testing.T) string {
	t.Helper()

	binary := filepath.Join(t.TempDir(), "odh")
	arguments := append([]string{"build"}, coveragetest.BuildFlags()...)
	arguments = append(arguments, "-o", binary, "./cmd/odh")
	command := exec.Command("go", arguments...)
	command.Dir = repositoryRoot(t)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build odh: %v\n%s", err, output)
	}
	return binary
}

func repositoryRoot(t *testing.T) string {
	t.Helper()

	directory, err := os.Getwd()
	if err != nil {
		t.Fatalf("working directory: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(directory, "go.mod")); err == nil {
			return directory
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			t.Fatal("no go.mod above the test directory")
		}
		directory = parent
	}
}
