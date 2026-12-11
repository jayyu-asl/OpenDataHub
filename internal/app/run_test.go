package app_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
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
	"github.com/jayyu-asl/OpenDataHub/internal/config"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore/keystoretest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	postgresDSNEnv = "ODH_TEST_POSTGRES_DSN"
	mysqlDSNEnv    = "ODH_TEST_MYSQL_DSN"
	requireDBEnv   = "ODH_TEST_REQUIRE_DB"

	fixtureDNSName        = "manager.example.test"
	shippedDefinitionsDir = "../../contracts/definitions"
	fixturePassphrase     = "a passphrase only the tests hold"
)

type hostFixture struct {
	root             string
	manifestPath     string
	stateDir         string
	manifest         map[string]any
	keystorePath     string
	keystoreIdentity keystore.Identity
	agentAddress     string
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

	identity := fixtureIdentity(t, fixtureDNSName)
	keystorePath := filepath.Join(root, "controller.age")
	keystoretest.Seal(t, keystorePath, fixturePassphrase, identity)
	t.Setenv(config.EnvKeystorePassphrase, fixturePassphrase)

	return hostFixture{
		root:             root,
		manifestPath:     path,
		stateDir:         filepath.Join(root, "state"),
		manifest:         manifest,
		keystorePath:     keystorePath,
		keystoreIdentity: identity,
		agentAddress:     freeAddress(t),
	}
}

func fixtureIdentity(t *testing.T, dnsName string) keystore.Identity {
	t.Helper()

	now := time.Now().UTC()
	root := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, root, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	return keystoretest.Identity(t, intermediate, root, dnsName)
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

func configBody(t *testing.T, fixture hostFixture, dsn string) string {
	t.Helper()

	return configBodyAt(fixture, dsn, freeAddress(t))
}

func configBodyAt(fixture hostFixture, dsn string, listen string) string {
	return fmt.Sprintf("listen: %q\nstate_dir: %q\ndatabase:\n  dsn: %q\nhost_contract:\n  path: %q\n%s",
		listen, fixture.stateDir, dsn, fixture.manifestPath, identitySections(fixture))
}

func identitySections(fixture hostFixture) string {
	return fmt.Sprintf("keystore:\n  path: %q\ncontroller:\n  dns_name: %q\nagent:\n  listen: %q\n",
		fixture.keystorePath, fixtureDNSName, fixture.agentAddress)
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
		config   func(t *testing.T, fixture hostFixture) (string, distribution.Trust)
		expected string
	}{
		{
			name:     "no config file given",
			config:   func(t *testing.T, fixture hostFixture) (string, distribution.Trust) { return "", distribution.Trust{} },
			expected: "config: no config file given",
		},
		{
			name: "unknown key",
			config: func(t *testing.T, fixture hostFixture) (string, distribution.Trust) {
				return writeConfig(t, configBody(t, fixture, "postgres://odh:odh@db/odh")+"tls:\n  cert: /etc/odh-manager/ca/tls.crt\n"), distribution.Trust{}
			},
			expected: "config: unknown key tls",
		},
		{
			name: "missing required field",
			config: func(t *testing.T, fixture hostFixture) (string, distribution.Trust) {
				return writeConfig(t, fmt.Sprintf("listen: %q\n", freeAddress(t))), distribution.Trust{}
			},
			expected: "config: missing required field state_dir",
		},
		{
			name: "host contract manifest missing",
			config: func(t *testing.T, fixture hostFixture) (string, distribution.Trust) {
				return writeConfig(t, fmt.Sprintf("listen: %q\nstate_dir: %q\ndatabase:\n  dsn: \"postgres://odh:odh@db/odh\"\nhost_contract:\n  path: %q\n%s",
					freeAddress(t), fixture.stateDir, filepath.Join(t.TempDir(), "absent.json"), identitySections(fixture))), distribution.Trust{}
			},
			expected: "preflight: host contract manifest not found",
		},
		{
			name: "unsupported operating system",
			config: func(t *testing.T, fixture hostFixture) (string, distribution.Trust) {
				fixture.manifest["os_id"] = "debian"
				fixture.manifest["os_version"] = "12"
				fixture.writeManifest(t)
				return writeConfig(t, configBody(t, fixture, "postgres://odh:odh@db/odh")), distribution.Trust{}
			},
			expected: "preflight: unsupported os family: debian 12",
		},
		{
			name: "state directory not writable",
			config: func(t *testing.T, fixture hostFixture) (string, distribution.Trust) {
				sealed := filepath.Join(fixture.root, "sealed")
				if err := os.Mkdir(sealed, 0o555); err != nil {
					t.Fatalf("mkdir sealed: %v", err)
				}
				if err := os.Chmod(sealed, 0o555); err != nil {
					t.Fatalf("chmod sealed: %v", err)
				}
				return writeConfig(t, fmt.Sprintf("listen: %q\nstate_dir: %q\ndatabase:\n  dsn: \"postgres://odh:odh@db/odh\"\nhost_contract:\n  path: %q\n%s",
					freeAddress(t), sealed, fixture.manifestPath, identitySections(fixture))), distribution.Trust{}
			},
			expected: "preflight: state dir not writable",
		},
		{
			name: "a definition with a malformed field",
			config: func(t *testing.T, fixture hostFixture) (string, distribution.Trust) {
				return pinnedDefinitionsConfig(t, fixture, "postgres://odh:odh@db/odh", func(document map[string]any) {
					role := document["roles"].([]any)[0].(map[string]any)
					delete(role["account"].(map[string]any), "creation")
				})
			},
			expected: "definition zookeeper: schema: roles[0].account.creation",
		},
		{
			name: "a definition at an unimplemented major",
			config: func(t *testing.T, fixture hostFixture) (string, distribution.Trust) {
				return pinnedDefinitionsConfig(t, fixture, "postgres://odh:odh@db/odh", func(document map[string]any) {
					document["schema_version"] = 2
				})
			},
			expected: "definition zookeeper: unimplemented_major: present=2: required=1",
		},
		{
			name: "a pinned definition whose document was changed after the pin",
			config: func(t *testing.T, fixture hostFixture) (string, distribution.Trust) {
				dir, schema := brokenDefinitions(t, func(document map[string]any) {
					document["service"] = "Apache ZooKeeper, repinned"
				})
				signed := signedDistributionForDefinition(t, dir, "zookeeper")
				document := documentSource(t, filepath.Join(dir, "zookeeper.json"))
				document["service"] = "Apache ZooKeeper, changed after the pin"
				writeDocument(t, filepath.Join(dir, "zookeeper.json"), document)
				body := configBody(t, fixture, "postgres://odh:odh@db/odh") +
					fmt.Sprintf("role_manifest:\n  path: %q\n  schema_path: %q\n", contractPath(t, "roles", "starter-set.json"), contractPath(t, "roles", "role-manifest.schema.json")) +
					definitionsBlock(dir, schema) + distributionBlock(t, signed.path)
				return writeConfig(t, body), signed.trust
			},
			expected: "distribution: digest_mismatch",
		},
		{
			name: "definitions configured without the distribution manifest",
			config: func(t *testing.T, fixture hostFixture) (string, distribution.Trust) {
				dir, schema := brokenDefinitions(t, func(document map[string]any) {})
				return writeConfig(t, configBody(t, fixture, "postgres://odh:odh@db/odh")+definitionsBlock(dir, schema)), distribution.Trust{}
			},
			expected: "definitions: a definition is loaded only through its pin",
		},
		{
			name: "a role manifest its definitions do not generate",
			config: func(t *testing.T, fixture hostFixture) (string, distribution.Trust) {
				dir, schema := shippedDefinitions(t)
				signed := newSignedManifest(t, verifiableDistribution(t))
				return writeConfig(t, configBody(t, fixture, "postgres://odh:odh@db/odh")+definitionsBlock(dir, schema)+fmt.Sprintf("role_manifest:\n  path: %q\n  schema_path: %q\n", tamperedStarterSet(t), contractPath(t, "roles", "role-manifest.schema.json"))+distributionBlock(t, signed.path)), signed.trust
			},
			expected: "definition airflow: families[0].account",
		},
		{
			name: "unknown database dsn shape",
			config: func(t *testing.T, fixture hostFixture) (string, distribution.Trust) {
				return writeConfig(t, configBody(t, fixture, "sqlite3:///var/lib/odh/odh.db")), distribution.Trust{}
			},
			expected: "store: unknown dsn shape",
		},
		{
			name: "a signed manifest that is still a plan",
			config: func(t *testing.T, fixture hostFixture) (string, distribution.Trust) {
				signed := newSignedSource(t, checkedInDistribution(t))
				roleManifest := fmt.Sprintf("role_manifest:\n  path: %q\n  schema_path: %q\n", contractPath(t, "roles", "starter-set.json"), contractPath(t, "roles", "role-manifest.schema.json"))
				return writeConfig(t, configBody(t, fixture, "postgres://odh:odh@db/odh")+roleManifest+distributionBlock(t, signed.path)), signed.trust
			},
			expected: "distribution: plan_only",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			configPath, trust := tc.config(t, newHostFixture(t))

			err := app.Run(context.Background(), app.Options{ConfigPath: configPath, Trust: trust})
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

func pinnedDefinitionsConfig(t *testing.T, fixture hostFixture, dsn string, mutate func(document map[string]any)) (string, distribution.Trust) {
	t.Helper()

	dir, schema := brokenDefinitions(t, mutate)
	signed := signedDistributionForDefinition(t, dir, "zookeeper")
	body := configBody(t, fixture, dsn) +
		fmt.Sprintf("role_manifest:\n  path: %q\n  schema_path: %q\n", contractPath(t, "roles", "starter-set.json"), contractPath(t, "roles", "role-manifest.schema.json")) +
		definitionsBlock(dir, schema) + distributionBlock(t, signed.path)
	return writeConfig(t, body), signed.trust
}

func distributionBlock(t *testing.T, manifestPath string) string {
	t.Helper()

	return fmt.Sprintf("distribution_manifest:\n  path: %q\n  schema_path: %q\n",
		manifestPath, contractPath(t, "distribution", "distribution-manifest.schema.json"))
}

func signedDistributionForDefinition(t *testing.T, dir, id string) signedManifest {
	t.Helper()

	source, err := os.ReadFile(filepath.Join(dir, id+".json"))
	if err != nil {
		t.Fatalf("read the definition to pin: %v", err)
	}
	document := documentSource(t, filepath.Join(dir, id+".json"))
	sum := sha256.Sum256(source)

	pinned := pinnedDistributionDocument(t)
	pinned["definitions"] = []any{map[string]any{
		"id":    document["id"],
		"major": document["schema_version"],
		"adapter": map[string]any{
			"id":    document["adapter"].(map[string]any)["id"],
			"major": document["adapter"].(map[string]any)["major"],
		},
		"document": "sha256:" + hex.EncodeToString(sum[:]),
	}}
	body, err := json.Marshal(pinned)
	if err != nil {
		t.Fatalf("encode the mutated distribution: %v", err)
	}
	return newSignedSource(t, body)
}

func pinnedDistributionDocument(t *testing.T) map[string]any {
	t.Helper()

	var document map[string]any
	if err := json.Unmarshal(verifiableDistribution(t), &document); err != nil {
		t.Fatalf("decode the checked-in distribution: %v", err)
	}
	return document
}

func documentSource(t *testing.T, path string) map[string]any {
	t.Helper()

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var document map[string]any
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return document
}

func writeDocument(t *testing.T, path string, document map[string]any) {
	t.Helper()

	body, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func tamperedStarterSet(t *testing.T) string {
	t.Helper()

	source, err := os.ReadFile(contractPath(t, "roles", "starter-set.json"))
	if err != nil {
		t.Fatalf("read the starter set: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("decode the starter set: %v", err)
	}
	document["families"].([]any)[0].(map[string]any)["account"] = "odh-elsewhere"
	tampered, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the tampered starter set: %v", err)
	}
	path := filepath.Join(t.TempDir(), "starter-set.json")
	if err := os.WriteFile(path, tampered, 0o644); err != nil {
		t.Fatalf("write the tampered starter set: %v", err)
	}
	return path
}

func definitionsBlock(path, schema string) string {
	return fmt.Sprintf("definitions:\n  path: %q\n  schema_path: %q\n", path, schema)
}

func brokenDefinitions(t *testing.T, mutate func(document map[string]any)) (string, string) {
	t.Helper()

	dir := t.TempDir()
	schemaPath := filepath.Join(dir, "definition.schema.json")
	copyFile(t, filepath.Join(shippedDefinitionsDir, "definition.schema.json"), schemaPath)

	source, err := os.ReadFile(filepath.Join(shippedDefinitionsDir, "zookeeper.json"))
	if err != nil {
		t.Fatalf("read the shipped definition: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("decode the shipped definition: %v", err)
	}
	mutate(document)

	body, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the broken definition: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "zookeeper.json"), body, 0o644); err != nil {
		t.Fatalf("write the broken definition: %v", err)
	}
	return dir, schemaPath
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()

	source, err := os.ReadFile(from)
	if err != nil {
		t.Fatalf("read %s: %v", from, err)
	}
	if err := os.WriteFile(to, source, 0o644); err != nil {
		t.Fatalf("write %s: %v", to, err)
	}
}

func shippedDefinitions(t *testing.T) (string, string) {
	t.Helper()

	dir, err := filepath.Abs(shippedDefinitionsDir)
	if err != nil {
		t.Fatalf("resolve %s: %v", shippedDefinitionsDir, err)
	}
	return dir, filepath.Join(dir, "definition.schema.json")
}

func TestRunLoadsTheShippedDefinitions(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		fixture := newHostFixture(t)
		dir, schema := shippedDefinitions(t)
		signed := newSignedManifest(t, verifiableDistribution(t))
		body := configBody(t, fixture, database.DSN) +
			fmt.Sprintf("role_manifest:\n  path: %q\n  schema_path: %q\n", contractPath(t, "roles", "starter-set.json"), contractPath(t, "roles", "role-manifest.schema.json")) +
			definitionsBlock(dir, schema) + distributionBlock(t, signed.path)
		configPath := writeConfig(t, body)

		running := startManager(t, configPath, app.Options{Trust: signed.trust})
		waitForHealth(t, running)

		status, body := get(t, running.address+"/api/v1/components/definitions/zookeeper")
		if status == http.StatusNotFound || !strings.Contains(body, "bootstrap_required") {
			t.Fatalf("the definition route = %d (%s), want the route to exist and refuse a caller with no identity", status, body)
		}

		if err := running.stop(t); err != nil {
			t.Fatalf("run: %v", err)
		}
	})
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
	finished   chan struct{}
	cancel     context.CancelFunc
	once       sync.Once
	stopErr    error

	mu  sync.Mutex
	err error
}

func startManager(t *testing.T, configPath string, supplied ...app.Options) *manager {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	agentListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen on the agent channel: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	running := &manager{
		address:    "http://" + listener.Addr().String(),
		tcpAddress: listener.Addr().String(),
		finished:   make(chan struct{}),
		cancel:     cancel,
	}
	var options app.Options
	if len(supplied) > 0 {
		options = supplied[0]
	}
	options.ConfigPath = configPath
	options.Listener = listener
	options.AgentListener = agentListener
	go func() {
		err := app.Run(ctx, options)
		_ = listener.Close()
		_ = agentListener.Close()
		running.mu.Lock()
		running.err = err
		running.mu.Unlock()
		close(running.finished)
	}()
	t.Cleanup(func() { _ = running.stop(t) })
	return running
}

func (m *manager) outcome() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.err
}

func (m *manager) stop(t *testing.T) error {
	t.Helper()

	m.once.Do(func() {
		m.cancel()
		select {
		case <-m.finished:
		case <-time.After(20 * time.Second):
			m.stopErr = errors.New("the manager did not shut down")
		}
	})
	if m.stopErr != nil {
		return m.stopErr
	}
	return m.outcome()
}

func TestRunMigratesAFreshDatabaseThenServes(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		fixture := newHostFixture(t)
		configPath := writeConfig(t, configBody(t, fixture, database.DSN))

		running := startManager(t, configPath)
		waitForHealth(t, running)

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
		configPath := writeConfig(t, configBody(t, fixture, database.DSN))

		running := startManager(t, configPath)
		waitForHealth(t, running)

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
		waitForHealth(t, restarted)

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
		configPath := writeConfig(t, configBody(t, fixture, database.DSN))

		active := startManager(t, configPath)
		waitForHealth(t, active)
		standby := startManager(t, configPath)
		waitForHealth(t, standby)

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

var testClient = &http.Client{Timeout: 5 * time.Second}

func get(t *testing.T, url string) (int, string) {
	t.Helper()

	response, err := testClient.Get(url)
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

func waitForHealth(t *testing.T, running *manager) {
	t.Helper()

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-running.finished:
			t.Fatalf("the manager stopped before answering /healthz: %v", running.outcome())
		default:
		}
		status, _ := get(t, running.address+"/healthz")
		if status == http.StatusOK {
			return
		}
		select {
		case <-running.finished:
			t.Fatalf("the manager stopped before answering /healthz: %v", running.outcome())
		case <-time.After(50 * time.Millisecond):
		}
	}
	t.Fatalf("the manager did not answer %s/healthz", running.address)
}

func contractPath(t *testing.T, parts ...string) string {
	t.Helper()

	absolute, err := filepath.Abs(filepath.Join(append([]string{"..", "..", "contracts"}, parts...)...))
	if err != nil {
		t.Fatalf("resolve the contract path: %v", err)
	}
	return absolute
}

func deliveryConfigBody(t *testing.T, fixture hostFixture, dsn string) (string, distribution.Trust) {
	t.Helper()

	root := t.TempDir()
	mediaRoot := filepath.Join(root, "media")
	if err := os.Mkdir(mediaRoot, 0o755); err != nil {
		t.Fatalf("mkdir media root: %v", err)
	}
	keyPath := filepath.Join(root, "manager")
	if err := os.WriteFile(keyPath, []byte("not read at start-up"), 0o600); err != nil {
		t.Fatalf("write the manager key: %v", err)
	}
	signed := newSignedManifest(t, verifiableDistribution(t))

	return configBody(t, fixture, dsn) + fmt.Sprintf(`role_manifest:
  path: %q
  schema_path: %q
distribution_manifest:
  path: %q
  schema_path: %q
  media_root: %q
bootstrap:
  ssh_key_path: %q
`,
		contractPath(t, "roles", "starter-set.json"),
		contractPath(t, "roles", "role-manifest.schema.json"),
		signed.path,
		contractPath(t, "distribution", "distribution-manifest.schema.json"),
		mediaRoot, keyPath), signed.trust
}

func TestDeliveryRoutesExistOnlyWhenTheDeliveryServiceIsWired(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		fixture := newHostFixture(t)

		configPath, trust := deliveryConfigBody(t, fixture, database.DSN)
		wired := startManager(t, writeConfig(t, configPath), app.Options{Trust: trust})
		waitForHealth(t, wired)
		status, body := get(t, wired.address+"/api/v1/clusters/cluster-a/hosts/host-a/bundles")
		if status == http.StatusNotFound || !strings.Contains(body, "bootstrap_required") {
			t.Fatalf("the bundle route of a wired manager = %d (%s), want the route to exist and refuse a caller with no identity", status, body)
		}
		if err := wired.stop(t); err != nil {
			t.Fatalf("run: %v", err)
		}

		plain := startManager(t, writeConfig(t, configBody(t, fixture, database.DSN)))
		waitForHealth(t, plain)
		status, body = get(t, plain.address+"/api/v1/clusters/cluster-a/hosts/host-a/bundles")
		if status != http.StatusNotFound {
			t.Fatalf("the bundle route of a manager without delivery = %d (%s), want no route at all", status, body)
		}
		if err := plain.stop(t); err != nil {
			t.Fatalf("run: %v", err)
		}
	})
}

func checkedInDistribution(t *testing.T) []byte {
	t.Helper()

	source, err := os.ReadFile(contractPath(t, "distribution", "distribution-manifest.json"))
	if err != nil {
		t.Fatalf("read the checked-in distribution: %v", err)
	}
	return source
}

func verifiableDistribution(t *testing.T) []byte {
	t.Helper()

	var document map[string]any
	if err := json.Unmarshal(checkedInDistribution(t), &document); err != nil {
		t.Fatalf("decode the checked-in distribution: %v", err)
	}
	document["plan_only"] = false
	for _, entry := range document["artifacts"].([]any) {
		artifact := entry.(map[string]any)
		if len(artifact["evidence"].([]any)) > 0 {
			continue
		}
		artifact["evidence"] = []any{map[string]any{
			"id":     artifact["id"].(string) + "-checksum",
			"kind":   "checksum",
			"tool":   "sha256sum",
			"scope":  "integrity_aid",
			"digest": "sha256:" + strings.Repeat("0", 64),
		}}
	}
	body, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the verifiable distribution: %v", err)
	}
	return body
}

type signedManifest struct {
	path  string
	trust distribution.Trust
}

func newSignedManifest(t *testing.T, signed []byte) signedManifest {
	t.Helper()

	return newSignedSource(t, verifiableDistribution(t), signed)
}

func newSignedSource(t *testing.T, source []byte, signed ...[]byte) signedManifest {
	t.Helper()

	covered := source
	if len(signed) > 0 {
		covered = signed[0]
	}

	const keyID = "manager-process-test"

	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("draw a signing key: %v", err)
	}
	trust, err := distribution.NewTrust(distribution.Key{ID: keyID, PublicKey: public})
	if err != nil {
		t.Fatalf("admit the test trust material: %v", err)
	}

	path := filepath.Join(t.TempDir(), "distribution-manifest.json")
	if err := os.WriteFile(path, source, 0o600); err != nil {
		t.Fatalf("write the distribution manifest: %v", err)
	}
	document, err := json.Marshal(map[string]string{
		"key_id":    keyID,
		"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(private, covered)),
	})
	if err != nil {
		t.Fatalf("encode the signature: %v", err)
	}
	if err := os.WriteFile(distribution.SignaturePath(path), document, 0o600); err != nil {
		t.Fatalf("write the signature: %v", err)
	}
	return signedManifest{path: path, trust: trust}
}

func distributionConfigBody(t *testing.T, fixture hostFixture, dsn, manifestPath string) string {
	t.Helper()

	return configBody(t, fixture, dsn) + fmt.Sprintf(`role_manifest:
  path: %q
  schema_path: %q
distribution_manifest:
  path: %q
  schema_path: %q
`,
		contractPath(t, "roles", "starter-set.json"),
		contractPath(t, "roles", "role-manifest.schema.json"),
		manifestPath,
		contractPath(t, "distribution", "distribution-manifest.schema.json"))
}

func TestRunRefusesADistributionManifestItCannotVerify(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		cases := []struct {
			name     string
			manifest func(t *testing.T) (string, distribution.Trust)
			expected string
		}{
			{
				name: "absent signature",
				manifest: func(t *testing.T) (string, distribution.Trust) {
					return contractPath(t, "distribution", "distribution-manifest.json"), distribution.Trust{}
				},
				expected: "distribution: signature_missing",
			},
			{
				name: "untrusted key",
				manifest: func(t *testing.T) (string, distribution.Trust) {
					return newSignedManifest(t, checkedInDistribution(t)).path, distribution.Trust{}
				},
				expected: "distribution: untrusted_key",
			},
			{
				name: "signature over other bytes",
				manifest: func(t *testing.T) (string, distribution.Trust) {
					signed := newSignedManifest(t, []byte(`{"schema_version":1}`))
					return signed.path, signed.trust
				},
				expected: "distribution: signature_invalid",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fixture := newHostFixture(t)
				manifestPath, trust := tc.manifest(t)
				configPath := writeConfig(t, distributionConfigBody(t, fixture, database.DSN, manifestPath))

				err := app.Run(context.Background(), app.Options{ConfigPath: configPath, Trust: trust})
				if err == nil {
					t.Fatal("the manager started with a distribution manifest it cannot verify")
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
	})
}

func TestRunStartsWithAnInjectedTrustAndASignedDistribution(t *testing.T) {
	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		fixture := newHostFixture(t)
		signed := newSignedManifest(t, verifiableDistribution(t))
		configPath := writeConfig(t, distributionConfigBody(t, fixture, database.DSN, signed.path))

		running := startManager(t, configPath, app.Options{Trust: signed.trust})
		waitForHealth(t, running)

		status, body := get(t, running.address+"/api/v1/version")
		if status != http.StatusOK {
			t.Fatalf("version status = %d (%s)", status, body)
		}
		if err := running.stop(t); err != nil {
			t.Fatalf("run: %v", err)
		}
	})
}
