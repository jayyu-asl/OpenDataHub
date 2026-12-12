package seamb_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/coveragetest"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore/keystoretest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	passphrase  = "an enrollment fixture passphrase"
	dnsName     = "localhost"
	clusterName = "cluster-a"
	hostName    = "node-a.example.test"

	distributionKeyID    = "seam-b-test-release"
	distributionTrustEnv = "ODH_TEST_DISTRIBUTION_TRUST"
)

type fixture struct {
	root                     string
	stateDir                 string
	manifestPath             string
	keystorePath             string
	rootPEMPath              string
	distributionManifestPath string
	distributionTrustPath    string
	httpAddress              string
	agentAddress             string
	httpListener             net.Listener
	agentListener            net.Listener
	managerURL               string
	dsn                      string
	identity                 keystore.Identity
}

func newFixture(t *testing.T, dsn string) *fixture {
	t.Helper()

	root := t.TempDir()
	for _, name := range []string{"data", "config", "log", "state"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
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
			"data":   map[string]any{"path": filepath.Join(root, "data"), "owner": "odh-agent", "mode": "0750"},
			"config": map[string]any{"path": filepath.Join(root, "config"), "owner": "odh-agent", "mode": "0750"},
			"log":    map[string]any{"path": filepath.Join(root, "log"), "owner": "odh-agent", "mode": "0750"},
			"state":  map[string]any{"path": filepath.Join(root, "state"), "owner": "odh-agent", "mode": "0750"},
		},
	}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("encode the host contract: %v", err)
	}
	manifestPath := filepath.Join(root, "host-contract.json")
	if err := os.WriteFile(manifestPath, encoded, 0o600); err != nil {
		t.Fatalf("write the host contract: %v", err)
	}

	now := time.Now().UTC()
	rootCA := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, rootCA, dnsName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	identity := keystoretest.Identity(t, intermediate, rootCA, dnsName)
	keystorePath := filepath.Join(root, "controller.age")
	keystoretest.Seal(t, keystorePath, passphrase, identity)
	distributionManifestPath, distributionTrustPath := signedDistribution(t, root)
	rootPEMPath := filepath.Join(root, "root.pem")
	if err := os.WriteFile(rootPEMPath, []byte(identity.RootPEM), 0o644); err != nil {
		t.Fatalf("write the trust anchor: %v", err)
	}

	httpListener := listen(t, "manager")
	agentListener := listen(t, "agent channel")
	httpAddress := httpListener.Addr().String()
	agentAddress := agentListener.Addr().String()
	_, agentPort, err := net.SplitHostPort(agentAddress)
	if err != nil {
		t.Fatalf("split the agent address: %v", err)
	}
	return &fixture{
		root:                     root,
		identity:                 identity,
		stateDir:                 filepath.Join(root, "state"),
		manifestPath:             manifestPath,
		keystorePath:             keystorePath,
		rootPEMPath:              rootPEMPath,
		distributionManifestPath: distributionManifestPath,
		distributionTrustPath:    distributionTrustPath,
		httpAddress:              httpAddress,
		agentAddress:             agentAddress,
		httpListener:             httpListener,
		agentListener:            agentListener,
		managerURL:               "localhost:" + agentPort,
		dsn:                      dsn,
	}
}

func verifiableDistribution(t *testing.T) ([]byte, error) {
	t.Helper()

	source, err := os.ReadFile(filepath.Join(repositoryRoot(t), "contracts", "distribution", "distribution-manifest.json"))
	if err != nil {
		return nil, err
	}
	var document map[string]any
	if err := json.Unmarshal(source, &document); err != nil {
		return nil, err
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
	return json.Marshal(document)
}

func signedDistribution(t *testing.T, root string) (string, string) {
	t.Helper()

	source, err := verifiableDistribution(t)
	if err != nil {
		t.Fatalf("read the checked-in distribution: %v", err)
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("draw the distribution signing key: %v", err)
	}

	manifestPath := filepath.Join(root, "distribution-manifest.json")
	if err := os.WriteFile(manifestPath, source, 0o600); err != nil {
		t.Fatalf("write the distribution manifest: %v", err)
	}
	signature, err := json.Marshal(map[string]string{
		"key_id":    distributionKeyID,
		"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(private, source)),
	})
	if err != nil {
		t.Fatalf("encode the distribution signature: %v", err)
	}
	if err := os.WriteFile(distribution.SignaturePath(manifestPath), signature, 0o600); err != nil {
		t.Fatalf("write the distribution signature: %v", err)
	}

	trust, err := json.Marshal(map[string]string{
		"key_id":     distributionKeyID,
		"public_key": base64.StdEncoding.EncodeToString(public),
	})
	if err != nil {
		t.Fatalf("encode the distribution trust: %v", err)
	}
	trustPath := filepath.Join(root, "distribution-trust.json")
	if err := os.WriteFile(trustPath, trust, 0o600); err != nil {
		t.Fatalf("write the distribution trust: %v", err)
	}
	return manifestPath, trustPath
}

func (f *fixture) startManager(t *testing.T, binary, configPath string) *child {
	t.Helper()

	return f.startManagerOn(t, binary, configPath, f.httpListener, f.agentListener)
}

func (f *fixture) startManagerOn(t *testing.T, binary, configPath string, httpListener, agentListener net.Listener) *child {
	t.Helper()

	return start(t, binary, []string{"--config", configPath}, []string{
		"ODH_KEYSTORE_PASSPHRASE=" + passphrase,
		distributionTrustEnv + "=" + f.distributionTrustPath,
	}, httpListener, agentListener)
}

func (f *fixture) config(t *testing.T) string {
	t.Helper()

	body := fmt.Sprintf(`listen: %q
state_dir: %q
database:
  dsn: %q
host_contract:
  path: %q
keystore:
  path: %q
controller:
  dns_name: %q
agent:
  listen: %q
role_manifest:
  path: %q
  schema_path: %q
distribution_manifest:
  path: %q
  schema_path: %q
`, f.httpAddress, f.stateDir, f.dsn, f.manifestPath, f.keystorePath, dnsName, f.agentAddress,
		filepath.Join(repositoryRoot(t), "contracts", "roles", "starter-set.json"),
		filepath.Join(repositoryRoot(t), "contracts", "roles", "role-manifest.schema.json"),
		f.distributionManifestPath,
		filepath.Join(repositoryRoot(t), "contracts", "distribution", "distribution-manifest.schema.json"))
	path := filepath.Join(f.root, "odh.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write the manager config: %v", err)
	}
	return path
}

func (f *fixture) agentConfig(t *testing.T, hostname, publicKeyPath, stateDir string) string {
	t.Helper()

	body := fmt.Sprintf(`manager:
  address: %q
ca_path: %q
state_dir: %q
hostname: %q
ssh_host_key: %q
role_manifest: %q
role_manifest_schema: %q
heartbeat: 200ms
`, f.managerURL, f.rootPEMPath, stateDir, hostname, publicKeyPath,
		filepath.Join(repositoryRoot(t), "contracts", "roles", "starter-set.json"),
		filepath.Join(repositoryRoot(t), "contracts", "roles", "role-manifest.schema.json"))
	path := filepath.Join(f.root, "agent.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write the agent config: %v", err)
	}
	return path
}

func listen(t *testing.T, name string) net.Listener {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for the %s: %v", name, err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

type child struct {
	command *exec.Cmd
	logPath string
	exit    chan struct{}
	once    sync.Once

	mu     sync.Mutex
	waited error
}

func start(t *testing.T, binary string, arguments []string, extraEnv []string, listeners ...net.Listener) *child {
	t.Helper()

	logPath := filepath.Join(t.TempDir(), "process.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create the process log: %v", err)
	}
	command := exec.Command(binary, arguments...)
	command.Stdout = logFile
	command.Stderr = logFile
	command.Env = coveragetest.Environment(t, append(os.Environ(), extraEnv...))
	for _, listener := range listeners {
		file, err := listener.(*net.TCPListener).File()
		if err != nil {
			_ = logFile.Close()
			t.Fatalf("hand the listener of %s to the process: %v", listener.Addr(), err)
		}
		defer func() { _ = file.Close() }()
		command.ExtraFiles = append(command.ExtraFiles, file)
	}
	if err := command.Start(); err != nil {
		_ = logFile.Close()
		t.Fatalf("start %s: %v", binary, err)
	}

	running := &child{command: command, logPath: logPath, exit: make(chan struct{})}
	go func() {
		err := command.Wait()
		_ = logFile.Close()
		running.mu.Lock()
		running.waited = err
		running.mu.Unlock()
		close(running.exit)
	}()
	t.Cleanup(func() { running.stop(t) })
	return running
}

func (c *child) exited() bool {
	select {
	case <-c.exit:
		return true
	default:
		return false
	}
}

func (c *child) result() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.waited
}

func (c *child) output() string {
	source, err := os.ReadFile(c.logPath)
	if err != nil {
		return err.Error()
	}
	return string(source)
}

func (c *child) wait(t *testing.T, limit time.Duration) error {
	t.Helper()

	select {
	case <-c.exit:
		return c.result()
	case <-time.After(limit):
		t.Fatalf("the process did not stop within %v:\n%s", limit, c.output())
		return nil
	}
}

func (c *child) terminate(t *testing.T) {
	t.Helper()

	if c.exited() {
		return
	}
	if err := c.command.Process.Signal(syscall.SIGTERM); err != nil {
		_ = c.command.Process.Kill()
	}
	select {
	case <-c.exit:
	case <-time.After(20 * time.Second):
		_ = c.command.Process.Kill()
		<-c.exit
	}
}

func (c *child) stop(t *testing.T) {
	t.Helper()

	c.once.Do(func() { c.terminate(t) })
}

func waitForChannel(t *testing.T, f *fixture, running *child, address string) {
	t.Helper()

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(f.identity.RootPEM)) {
		t.Fatal("the fixture root is not a PEM certificate")
	}
	dialer := &net.Dialer{Timeout: 300 * time.Millisecond}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if running.exited() {
			t.Fatalf("the manager exited before serving the agent channel: %v\n%s", running.result(), running.output())
		}
		connection, err := tls.DialWithDialer(dialer, "tcp", address, &tls.Config{
			RootCAs:    roots,
			ServerName: dnsName,
			MinVersion: tls.VersionTLS12,
		})
		if err == nil {
			_ = connection.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("the manager did not serve the agent channel at %s\n%s", address, running.output())
}

func openDatabase(t *testing.T, dsn string) *store.DB {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	handle, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open the database: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	return handle
}

func waitFor(t *testing.T, description string, check func() bool) {
	t.Helper()

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

func waitForLastSeen(t *testing.T, db *store.DB, hostID string, after time.Time) time.Time {
	t.Helper()

	var seen sql.NullTime
	waitFor(t, "the host heartbeat", func() bool {
		query := db.Rebind("SELECT last_seen_at FROM host WHERE host_id = ?")
		if err := db.SQL().QueryRowContext(context.Background(), query, hostID).Scan(&seen); err != nil {
			return false
		}
		return seen.Valid && seen.Time.UTC().After(after)
	})
	return seen.Time.UTC()
}

func agentState(t *testing.T, stateDir string) agentclient.State {
	t.Helper()

	state, err := agentclient.LoadState(stateDir)
	if err != nil {
		t.Fatalf("load the agent state: %v", err)
	}
	return state
}

func requireFile(t *testing.T, path string) {
	t.Helper()

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("%s is missing: %v", path, err)
	}
}

func requireKeyMode(t *testing.T, path string) {
	t.Helper()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("%s is missing: %v", path, err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("%s mode = %o, want 0600", path, info.Mode().Perm())
	}
}
