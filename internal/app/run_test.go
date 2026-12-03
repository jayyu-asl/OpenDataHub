package app_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	postgresDSNEnv = "ODH_TEST_POSTGRES_DSN"
	mysqlDSNEnv    = "ODH_TEST_MYSQL_DSN"
	requireDBEnv   = "ODH_TEST_REQUIRE_DB"
)

type hostFixture struct {
	root         string
	manifestPath string
	stateDir     string
	manifest     map[string]any
}

func newHostFixture(t *testing.T) hostFixture {
	t.Helper()

	root := t.TempDir()
	for _, name := range []string{"data", "config", "log", "state"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
	}

	entry := func(name string) map[string]any {
		return map[string]any{
			"path":  filepath.Join(root, name),
			"owner": "odh-agent",
			"mode":  "0750",
		}
	}
	manifest := map[string]any{
		"schema_version": 1,
		"os_id":          "rhel",
		"os_version":     "9.4",
		"principals": map[string]any{
			"install": map[string]any{"name": "odh-install", "uid": 900},
			"agent":   map[string]any{"name": "odh-agent", "uid": 901},
		},
		"paths": map[string]any{
			"data":   entry("data"),
			"config": entry("config"),
			"log":    entry("log"),
			"state":  entry("state"),
		},
	}

	path := filepath.Join(root, "host-contract.json")
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	return hostFixture{
		root:         root,
		manifestPath: path,
		stateDir:     filepath.Join(root, "state"),
		manifest:     manifest,
	}
}

func (f hostFixture) writeManifest(t *testing.T) {
	t.Helper()

	body, err := json.Marshal(f.manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(f.manifestPath, body, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "odh.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func configBody(fixture hostFixture, dsn string) string {
	return configBodyAt(fixture, dsn, "127.0.0.1:18443")
}

func configBodyAt(fixture hostFixture, dsn string, listen string) string {
	return fmt.Sprintf("listen: %q\nstate_dir: %q\ndatabase:\n  dsn: %q\nhost_contract:\n  path: %q\n",
		listen, fixture.stateDir, dsn, fixture.manifestPath)
}

func freeAddress(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("close the probe listener: %v", err)
	}
	return address
}

func TestRunRefusesWithANamedReason(t *testing.T) {
	t.Setenv("ODH_DATABASE_DSN", "")

	cases := []struct {
		name     string
		config   func(t *testing.T, fixture hostFixture) string
		expected string
	}{
		{
			name:     "no config file given",
			config:   func(t *testing.T, fixture hostFixture) string { return "" },
			expected: "config: no config file given",
		},
		{
			name: "unknown key",
			config: func(t *testing.T, fixture hostFixture) string {
				return writeConfig(t, configBody(fixture, "postgres://odh:odh@db/odh")+"tls:\n  cert: /etc/odh/tls.crt\n")
			},
			expected: "config: unknown key tls",
		},
		{
			name: "missing required field",
			config: func(t *testing.T, fixture hostFixture) string {
				return writeConfig(t, "listen: \"127.0.0.1:18443\"\n")
			},
			expected: "config: missing required field state_dir",
		},
		{
			name: "host contract manifest missing",
			config: func(t *testing.T, fixture hostFixture) string {
				return writeConfig(t, fmt.Sprintf("listen: \"127.0.0.1:18443\"\nstate_dir: %q\ndatabase:\n  dsn: \"postgres://odh:odh@db/odh\"\nhost_contract:\n  path: %q\n",
					fixture.stateDir, filepath.Join(t.TempDir(), "absent.json")))
			},
			expected: "preflight: host contract manifest not found",
		},
		{
			name: "unsupported operating system",
			config: func(t *testing.T, fixture hostFixture) string {
				fixture.manifest["os_id"] = "debian"
				fixture.manifest["os_version"] = "12"
				fixture.writeManifest(t)
				return writeConfig(t, configBody(fixture, "postgres://odh:odh@db/odh"))
			},
			expected: "preflight: unsupported os family: debian 12",
		},
		{
			name: "state directory not writable",
			config: func(t *testing.T, fixture hostFixture) string {
				sealed := filepath.Join(fixture.root, "sealed")
				if err := os.Mkdir(sealed, 0o555); err != nil {
					t.Fatalf("mkdir sealed: %v", err)
				}
				if err := os.Chmod(sealed, 0o555); err != nil {
					t.Fatalf("chmod sealed: %v", err)
				}
				return writeConfig(t, fmt.Sprintf("listen: \"127.0.0.1:18443\"\nstate_dir: %q\ndatabase:\n  dsn: \"postgres://odh:odh@db/odh\"\nhost_contract:\n  path: %q\n",
					sealed, fixture.manifestPath))
			},
			expected: "preflight: state dir not writable",
		},
		{
			name: "unknown database dsn shape",
			config: func(t *testing.T, fixture hostFixture) string {
				return writeConfig(t, configBody(fixture, "sqlite3:///var/lib/odh/odh.db"))
			},
			expected: "store: unknown dsn shape",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configPath := tc.config(t, newHostFixture(t))

			err := app.Run(context.Background(), app.Options{ConfigPath: configPath})
			if err == nil {
				t.Fatal("the manager started")
			}

			var refusal app.Refusal
			if !errors.As(err, &refusal) {
				t.Fatalf("err = %v, want a refusal", err)
			}
			if !strings.Contains(refusal.Reason, tc.expected) {
				t.Fatalf("reason = %q, want it to contain %q", refusal.Reason, tc.expected)
			}
		})
	}
}

func TestRegistryIsAssembledWithoutADatabase(t *testing.T) {
	handler := app.Registry(app.Dependencies{}).Handler(nil)
	server := httptestServer(handler, t)

	status, body := get(t, server+"/healthz")
	if status != http.StatusOK {
		t.Fatalf("healthz status = %d", status)
	}
	if !strings.Contains(body, `"status":"ok"`) {
		t.Fatalf("healthz body = %s", body)
	}

	status, body = get(t, server+"/api/v1/version")
	if status != http.StatusOK {
		t.Fatalf("version status = %d", status)
	}
	if !strings.Contains(body, `"version":"dev"`) {
		t.Fatalf("version body = %s", body)
	}

	status, body = get(t, server+"/readyz")
	if status != http.StatusServiceUnavailable {
		t.Fatalf("readyz status = %d, want 503 without a database", status)
	}
	if !strings.Contains(body, `"code":"unavailable"`) {
		t.Fatalf("readyz body = %s", body)
	}
}

type manager struct {
	address    string
	tcpAddress string
	done       chan error
	cancel     context.CancelFunc
	once       sync.Once
	err        error
}

func startManager(t *testing.T, configPath string) *manager {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	running := &manager{
		address:    "http://" + listener.Addr().String(),
		tcpAddress: listener.Addr().String(),
		done:       make(chan error, 1),
		cancel:     cancel,
	}
	go func() {
		running.done <- app.Run(ctx, app.Options{ConfigPath: configPath, Listener: listener})
	}()
	t.Cleanup(func() { _ = running.stop(t) })
	return running
}

func (m *manager) stop(t *testing.T) error {
	t.Helper()

	m.once.Do(func() {
		m.cancel()
		select {
		case m.err = <-m.done:
		case <-time.After(20 * time.Second):
			m.err = errors.New("the manager did not shut down")
		}
	})
	return m.err
}

func TestRunMigratesAFreshDatabaseThenServes(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		fixture := newHostFixture(t)
		configPath := writeConfig(t, configBody(fixture, database.DSN))

		running := startManager(t, configPath)
		waitForHealth(t, running.address)

		status, body := get(t, running.address+"/api/v1/version")
		if status != http.StatusOK {
			t.Fatalf("version status = %d", status)
		}
		if !strings.Contains(body, `"version":"dev"`) {
			t.Fatalf("version body = %s", body)
		}

		status, body = get(t, running.address+"/readyz")
		if status != http.StatusOK {
			t.Fatalf("readyz status = %d, body %s", status, body)
		}

		if err := running.stop(t); err != nil {
			t.Fatalf("run: %v", err)
		}
		if _, err := net.DialTimeout("tcp", running.tcpAddress, time.Second); err == nil {
			t.Fatal("the listener is still accepting connections after shutdown")
		}

		recorded := ledgerVersions(t, database)
		embedded := versions(store.SchemaMigrations(database.Engine))
		if len(recorded) == 0 || strings.Join(recorded, ",") != strings.Join(embedded, ",") {
			t.Fatalf("applied versions = %v, want %v", recorded, embedded)
		}
	})
}

func TestRunTakesTheControllerEpochAndReleasesItOnShutdown(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		fixture := newHostFixture(t)
		configPath := writeConfig(t, configBody(fixture, database.DSN))

		running := startManager(t, configPath)
		waitForHealth(t, running.address)

		db := database.Open(t)
		value, holder, live := epochRow(t, db)
		if !live || value != 1 || holder == "" {
			t.Fatalf("epoch = %d by %q live=%v, want the first active holder", value, holder, live)
		}

		if err := running.stop(t); err != nil {
			t.Fatalf("run: %v", err)
		}
		if _, _, live := epochRow(t, db); live {
			t.Fatal("the manager did not release the controller epoch on shutdown")
		}
		if n := countRows(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", "epoch_release"); n != 1 {
			t.Fatalf("epoch_release rows = %d, want 1", n)
		}

		restarted := startManager(t, configPath)
		waitForHealth(t, restarted.address)

		nextValue, nextHolder, nextLive := epochRow(t, db)
		if !nextLive || nextValue != value+1 || nextHolder == holder {
			t.Fatalf("epoch = %d by %q live=%v, want epoch %d by a new holder", nextValue, nextHolder, nextLive, value+1)
		}
		if n := countRows(t, db, "SELECT count(*) FROM controller_epoch"); n != 1 {
			t.Fatalf("controller_epoch rows = %d, want 1", n)
		}
		if n := countRows(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", "epoch_takeover"); n != 2 {
			t.Fatalf("epoch_takeover rows = %d, want 2", n)
		}
	})
}

func epochRow(t *testing.T, db *store.DB) (int64, string, bool) {
	t.Helper()

	var value int64
	var holder string
	var live int
	err := db.SQL().QueryRowContext(context.Background(),
		"SELECT epoch_value, holder, CASE WHEN expires_at > CURRENT_TIMESTAMP(6) THEN 1 ELSE 0 END FROM controller_epoch WHERE epoch_id = 1").Scan(&value, &holder, &live)
	if err != nil {
		t.Fatalf("read the controller epoch: %v", err)
	}
	return value, holder, live == 1
}

func countRows(t *testing.T, db *store.DB, query string, arguments ...any) int {
	t.Helper()

	var found int
	if err := db.SQL().QueryRowContext(context.Background(), db.Rebind(query), arguments...).Scan(&found); err != nil {
		t.Fatalf("count with %q: %v", query, err)
	}
	return found
}

func TestStandbyManagerServesAndRefusesManagementWrites(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		fixture := newHostFixture(t)
		configPath := writeConfig(t, configBody(fixture, database.DSN))

		active := startManager(t, configPath)
		waitForHealth(t, active.address)
		standby := startManager(t, configPath)
		waitForHealth(t, standby.address)

		db := database.Open(t)
		issued, err := auth.IssueBootstrapToken(context.Background(), db, time.Minute)
		if err != nil {
			t.Fatalf("issue the bootstrap token: %v", err)
		}
		payload := `{"token":"` + issued.Token + `","username":"administrator@example","password":"correct horse battery staple"}`

		refused, body := post(t, standby.address+"/api/v1/bootstrap", payload)
		if refused != http.StatusForbidden {
			t.Fatalf("standby bootstrap status = %d (%s)", refused, body)
		}
		if !strings.Contains(body, `"code":"forbidden"`) || !strings.Contains(body, `"reason":"epoch_not_held"`) {
			t.Fatalf("standby bootstrap body = %s", body)
		}
		detail := auditDetail(t, db, "deny")
		if !strings.Contains(detail, "epoch_not_held") {
			t.Fatalf("the refusal was not audited: %s", detail)
		}

		if status, body := get(t, standby.address+"/readyz"); status != http.StatusOK {
			t.Fatalf("standby readyz status = %d (%s)", status, body)
		}
		if status, body := get(t, standby.address+"/api/v1/version"); status != http.StatusOK {
			t.Fatalf("standby version status = %d (%s)", status, body)
		}

		accepted, body := post(t, active.address+"/api/v1/bootstrap", payload)
		if accepted != http.StatusCreated {
			t.Fatalf("active bootstrap status = %d (%s)", accepted, body)
		}
		if n := countRows(t, db, "SELECT count(*) FROM identity"); n != 1 {
			t.Fatalf("identities = %d, want the single bootstrap identity", n)
		}
	})
}

func post(t *testing.T, url string, payload string) (int, string) {
	t.Helper()

	response, err := http.Post(url, "application/json", strings.NewReader(payload))
	if err != nil {
		return 0, err.Error()
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return response.StatusCode, string(body)
}

func auditDetail(t *testing.T, db *store.DB, action string) string {
	t.Helper()

	var detail sql.NullString
	query := db.Rebind("SELECT detail FROM management_audit WHERE action = ? ORDER BY audit_id DESC LIMIT 1")
	if err := db.SQL().QueryRowContext(context.Background(), query, action).Scan(&detail); err != nil {
		t.Fatalf("read the %s audit detail: %v", action, err)
	}
	return detail.String
}

func TestRunRefusesWhenTheSchemaLedgerIsTampered(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		db := database.Open(t)
		if err := store.Migrate(context.Background(), db); err != nil {
			t.Fatalf("migrate: %v", err)
		}
		if _, err := db.SQL().ExecContext(context.Background(), db.Rebind("UPDATE schema_migration SET checksum = ? WHERE version = ?"),
			strings.Repeat("d", 64), "0001"); err != nil {
			t.Fatalf("tamper the ledger: %v", err)
		}

		fixture := newHostFixture(t)
		address := freeAddress(t)
		configPath := writeConfig(t, configBodyAt(fixture, database.DSN, address))

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		err := app.Run(ctx, app.Options{ConfigPath: configPath})
		if err == nil {
			t.Fatal("the manager started against a tampered schema ledger")
		}
		var refusal app.Refusal
		if !errors.As(err, &refusal) {
			t.Fatalf("err = %v, want a refusal", err)
		}
		if !strings.HasPrefix(refusal.Reason, "migration: ") {
			t.Fatalf("reason = %q, want the migration prefix", refusal.Reason)
		}
		if !strings.Contains(refusal.Reason, "store: checksum mismatch for version 0001") {
			t.Fatalf("reason = %q", refusal.Reason)
		}

		connection, dialErr := net.DialTimeout("tcp", address, 500*time.Millisecond)
		if dialErr == nil {
			_ = connection.Close()
			t.Fatal("the manager served a socket after the migration was refused")
		}
	})
}

func ledgerVersions(t *testing.T, database storetest.Database) []string {
	t.Helper()

	db := database.Open(t)
	rows, err := db.SQL().QueryContext(context.Background(), "SELECT version FROM schema_migration ORDER BY version")
	if err != nil {
		t.Fatalf("read the schema ledger: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var recorded []string
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			t.Fatalf("read a schema ledger row: %v", err)
		}
		recorded = append(recorded, version)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the schema ledger: %v", err)
	}
	return recorded
}

func versions(migrations []store.Migration) []string {
	listed := make([]string, 0, len(migrations))
	for _, migration := range migrations {
		listed = append(listed, migration.Version)
	}
	return listed
}

func httptestServer(handler http.Handler, t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	return "http://" + listener.Addr().String()
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()

	response, err := http.Get(url)
	if err != nil {
		return 0, err.Error()
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return response.StatusCode, string(body)
}

func waitForHealth(t *testing.T, address string) {
	t.Helper()

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		status, _ := get(t, address+"/healthz")
		if status == http.StatusOK {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the manager did not answer %s/healthz", address)
}
