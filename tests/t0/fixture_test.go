package t0_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentchannel"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/epoch"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore"
	"github.com/jayyu-asl/OpenDataHub/internal/keystore/keystoretest"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilegepreflight"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	t0DNSName     = "localhost"
	t0Passphrase  = "a t0 fixture keystore passphrase"
	t0Recovery    = "a t0 fixture recovery passphrase"
	t0Cluster     = "cluster-a"
	t0SecondHalf  = "cluster-b"
	t0HostName    = "node-a.example.test"
	t0Fingerprint = "SHA256:t0-fixture"
	t0Version     = "2.0.0"
	t0OldAgent    = "1.0.0"
	t0Unknown     = "0.9.0"
	t0Actor       = "administrator@example"
	t0Password    = "correct horse battery staple"

	t0Lease = time.Minute

	roleManifestPath = "../../contracts/roles/starter-set.json"
	roleSchemaPath   = "../../contracts/roles/role-manifest.schema.json"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock(base time.Time) *clock {
	return &clock{now: base.UTC()}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(duration time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(duration)
}

type fixture struct {
	root         string
	db           *store.DB
	dsn          string
	keystorePath string
	configPath   string
	identity     keystore.Identity
	clock        *clock
	epoch        *epoch.Service
	attempts     *attempt.Manager
	operations   *operation.Service
	inventory    *inventory.Service
	compat       *compat.Service
	accounts     *auth.Service
	listener     net.Listener
	transport    *grpc.Server
	rootPEM      []byte
	httpServer   *httptest.Server
	client       *http.Client
	guest        *http.Client
}

func declaredFamily(t *testing.T, manifest rolemanifest.Manifest, instance rolemanifest.RoleInstance) rolemanifest.Family {
	t.Helper()

	for _, family := range manifest.Families {
		if family.Family == instance.Family {
			return family
		}
	}
	t.Fatalf("the role manifest declares no %s family", instance.Family)
	return rolemanifest.Family{}
}

func declaredDerivation(t *testing.T) privilege.Derivation {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the declared role manifest: %v", err)
	}
	return privilege.NewDerivation(manifest)
}

type fixtureOption func(*fixtureOptions)

type fixtureOptions struct {
	preflight bool
	extend    func(t *testing.T, parts fixtureParts) (app.Dependencies, error)
}

type fixtureParts struct {
	DB         *store.DB
	Epoch      *epoch.Service
	Attempts   *attempt.Manager
	Operations *operation.Service
	Inventory  *inventory.Service
}

func withPrivilegePreflight() fixtureOption {
	return func(options *fixtureOptions) { options.preflight = true }
}

func withServices(extend func(t *testing.T, parts fixtureParts) (app.Dependencies, error)) fixtureOption {
	return func(options *fixtureOptions) { options.extend = extend }
}

func newFixture(t *testing.T, db *store.DB, dsn string, options ...fixtureOption) *fixture {
	t.Helper()

	settings := fixtureOptions{}
	for _, option := range options {
		option(&settings)
	}

	root := t.TempDir()
	for _, name := range []string{"data", "state"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatalf("create the %s directory: %v", name, err)
		}
	}

	now := time.Now().UTC()
	rootCA := keystoretest.Root(t, now.Add(-time.Hour), now.AddDate(10, 0, 0))
	intermediate := keystoretest.Intermediate(t, rootCA, t0DNSName, now.Add(-time.Hour), now.AddDate(2, 0, 0))
	identity := keystoretest.Identity(t, intermediate, rootCA, t0DNSName)

	keystorePath := filepath.Join(root, "controller.age")
	keystoretest.Seal(t, keystorePath, t0Passphrase, identity)

	configPath := filepath.Join(root, "odh.yaml")
	body := fmt.Sprintf(`listen: %q
state_dir: %q
database:
  dsn: %q
keystore:
  path: %q
controller:
  dns_name: %q
agent:
  listen: %q
`, "127.0.0.1:8443", filepath.Join(root, "state"), dsn, keystorePath, t0DNSName, "127.0.0.1:9443")
	if err := os.WriteFile(configPath, []byte(body), 0o600); err != nil {
		t.Fatalf("write the manager config: %v", err)
	}

	authority, err := epoch.New(epoch.Options{DB: db, Lease: t0Lease, Heartbeat: 10 * time.Second})
	if err != nil {
		t.Fatalf("build the epoch service: %v", err)
	}
	var preflight *privilegepreflight.Service
	var recorder attempt.PrivilegeRecorder
	var gate operation.PrivilegeGate
	if settings.preflight {
		manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
		if err != nil {
			t.Fatalf("load the role manifest: %v", err)
		}
		preflight, err = privilegepreflight.New(privilegepreflight.Options{DB: db, Manifest: manifest, Epoch: authority})
		if err != nil {
			t.Fatalf("build the privilege preflight service: %v", err)
		}
		recorder = preflight
		gate = preflight
	}

	derivation := declaredDerivation(t)
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: authority, Lease: t0Lease, Derivation: derivation, Privileges: recorder})
	if err != nil {
		t.Fatalf("build the attempt manager: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: authority, Attempts: attempts, Derivation: derivation, Privileges: gate})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	inventoryService, err := inventory.New(inventory.Options{DB: db, Epoch: authority})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}
	control := newClock(now)
	compatService, err := compat.New(compat.Options{DB: db, Epoch: authority, Attempts: attempts, Version: t0Version, Now: control.Now})
	if err != nil {
		t.Fatalf("build the compatibility service: %v", err)
	}
	accounts, err := auth.New(auth.Options{
		DB:              db,
		SessionIdle:     30 * time.Second,
		SessionAbsolute: 2 * time.Minute,
		BootstrapTTL:    time.Minute,
		CookieSecure:    false,
		Epoch:           authority,
	})
	if err != nil {
		t.Fatalf("build the auth service: %v", err)
	}

	dependencies := app.Dependencies{
		Store:     db,
		Auth:      accounts,
		Epoch:     authority,
		Inventory: inventoryService,
		Operation: operations,
		Preflight: preflight,
		Compat:    compatService,
	}
	if settings.extend != nil {
		extra, err := settings.extend(t, fixtureParts{
			DB:         db,
			Epoch:      authority,
			Attempts:   attempts,
			Operations: operations,
			Inventory:  inventoryService,
		})
		if err != nil {
			t.Fatalf("build the services of the fixture: %v", err)
		}
		dependencies.Bootstrap = extra.Bootstrap
		dependencies.RolePrep = extra.RolePrep
		dependencies.Delivery = extra.Delivery
		dependencies.Coverage = extra.Coverage
		dependencies.Component = extra.Component
		dependencies.Configuration = extra.Configuration
	}

	registry := app.Registry(dependencies)
	server := httptest.NewServer(registry.Handler(accounts))
	t.Cleanup(server.Close)

	f := &fixture{
		root:         root,
		db:           db,
		dsn:          dsn,
		keystorePath: keystorePath,
		configPath:   configPath,
		identity:     identity,
		clock:        control,
		epoch:        authority,
		attempts:     attempts,
		operations:   operations,
		inventory:    inventoryService,
		compat:       compatService,
		accounts:     accounts,
		httpServer:   server,
		client:       newClient(t),
		guest:        newClient(t),
	}
	t.Cleanup(f.stopChannel)
	return f
}

func (f *fixture) take(t *testing.T) epoch.Status {
	t.Helper()

	status, err := f.epoch.Take(context.Background())
	if err != nil {
		t.Fatalf("take the controller epoch: %v", err)
	}
	if status.Role != epoch.RoleActive {
		t.Fatalf("role = %s, want the single active manager", status.Role)
	}
	return status
}

func (f *fixture) startChannel(t *testing.T, identity keystore.Identity) {
	t.Helper()

	f.startChannelWith(t, identity, f.epoch)
}

func (f *fixture) startChannelWith(t *testing.T, identity keystore.Identity, authority *epoch.Service) {
	t.Helper()

	f.stopChannel()

	server, err := agentchannel.New(agentchannel.Options{
		DB:       f.db,
		Identity: identity,
		Epoch:    authority,
		Attempts: f.attempts,
		Compat:   f.compat,
		Version:  t0Version,
		Now:      f.clock.Now,
	})
	if err != nil {
		t.Fatalf("build the agent channel: %v", err)
	}
	tlsConfig, err := agentchannel.ServerTLSConfig(identity, time.Now().UTC())
	if err != nil {
		t.Fatalf("build the channel TLS config: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for the agent channel: %v", err)
	}
	transport := server.GRPCServer(tlsConfig)
	go func() { _ = transport.Serve(listener) }()

	f.listener = listener
	f.transport = transport
	f.identity = identity
	f.rootPEM = []byte(identity.RootPEM)
}

func (f *fixture) stopChannel() {
	if f.transport != nil {
		f.transport.Stop()
		f.transport = nil
	}
	if f.listener != nil {
		_ = f.listener.Close()
		f.listener = nil
	}
}

func (f *fixture) administrator() api.Principal {
	return api.Principal{
		Identity:  t0Actor,
		Effective: t0Actor,
		Method:    "bearer",
		Grants:    []api.Grant{{Scope: "*", Verb: "*", Object: "*"}},
	}
}

type enrolledAgent struct {
	agentID     string
	serial      string
	client      agentv1.AgentChannelClient
	certificate *tls.Certificate
}

func (f *fixture) enrol(t *testing.T, intended ...inventory.IntendedRole) enrolledAgent {
	t.Helper()

	ctx := context.Background()
	if _, err := f.inventory.CreateCluster(ctx, f.administrator(), t0Cluster); err != nil {
		t.Fatalf("create the cluster: %v", err)
	}
	host, err := f.inventory.CreateHost(ctx, f.administrator(), t0Cluster, t0HostName, t0Fingerprint, intended)
	if err != nil {
		t.Fatalf("create the host: %v", err)
	}
	issued, err := f.inventory.IssueEnrollmentToken(ctx, f.administrator(), t0Cluster, host.HostID)
	if err != nil {
		t.Fatalf("issue the enrollment token: %v", err)
	}

	keyPEM, requestPEM, err := agentclient.GenerateKeyAndRequest(t0HostName)
	if err != nil {
		t.Fatalf("generate the host key and request: %v", err)
	}
	response, err := f.agentClient(t, nil).Enroll(ctx, &agentv1.EnrollRequest{
		Token:                 issued.Token,
		Hostname:              t0HostName,
		SshHostKeyFingerprint: t0Fingerprint,
		CsrPem:                string(requestPEM),
	})
	if err != nil {
		t.Fatalf("enroll the agent: %v", err)
	}
	if !response.GetAccepted() {
		t.Fatalf("enrollment was refused: %s", response.GetReason())
	}

	certificate := f.leafCertificate(t, response, keyPEM)
	return enrolledAgent{
		agentID:     response.GetAgentId(),
		serial:      certificate.Leaf.SerialNumber.String(),
		client:      f.agentClient(t, certificate),
		certificate: certificate,
	}
}

func (f *fixture) agentClient(t *testing.T, certificate *tls.Certificate) agentv1.AgentChannelClient {
	t.Helper()

	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(f.rootPEM) {
		t.Fatal("the fixture root is not a PEM certificate")
	}
	config := &tls.Config{RootCAs: roots, ServerName: t0DNSName, MinVersion: tls.VersionTLS12}
	if certificate != nil {
		config.Certificates = []tls.Certificate{*certificate}
	}
	connection, err := grpc.NewClient(f.listener.Addr().String(), grpc.WithTransportCredentials(credentials.NewTLS(config)))
	if err != nil {
		t.Fatalf("dial the agent channel: %v", err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	return agentv1.NewAgentChannelClient(connection)
}

func (f *fixture) leafCertificate(t *testing.T, response *agentv1.EnrollResponse, keyPEM []byte) *tls.Certificate {
	t.Helper()

	key, err := keystore.ParsePrivateKeyPEM(keyPEM)
	if err != nil {
		t.Fatalf("parse the host key: %v", err)
	}
	leaf, err := keystore.ParseCertificatePEM([]byte(response.GetCertificatePem()))
	if err != nil {
		t.Fatalf("parse the issued certificate: %v", err)
	}
	chain := [][]byte{leaf.Raw}
	for _, entry := range response.GetChainPem() {
		certificate, err := keystore.ParseCertificatePEM([]byte(entry))
		if err != nil {
			t.Fatalf("parse a chain certificate: %v", err)
		}
		chain = append(chain, certificate.Raw)
	}
	return &tls.Certificate{Certificate: chain, PrivateKey: key, Leaf: leaf}
}

func (f *fixture) seedWork(t *testing.T, agentID string, host string, key string) attempt.Claimed {
	t.Helper()

	submission := operation.Submission{
		Scope:          t0Cluster,
		IdempotencyKey: key,
		Kind:           operation.Kind("restart"),
		Plan: operation.Plan{Steps: []operation.Step{{
			Name: "start-datanode",
			Targets: []operation.Target{{
				Ref:          "datanode/" + host + "/dn7",
				DesiredState: "running",
				Probe:        operation.ProbeUnitActive,
				EffectClass:  operation.EffectObserveFirst,
			}},
		}}},
		Actor:     t0Actor,
		Effective: t0Actor,
	}
	if _, err := f.operations.Submit(context.Background(), submission); err != nil {
		t.Fatalf("submit the operation %q: %v", key, err)
	}
	claimed, err := f.attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: agentID, Host: host})
	if err != nil {
		t.Fatalf("claim the operation %q: %v", key, err)
	}
	if !claimed.HasWork {
		t.Fatalf("the claim of %q received no work", key)
	}
	return claimed
}

func (f *fixture) do(t *testing.T, client *http.Client, method string, path string, payload any, headers map[string]string) (int, string) {
	t.Helper()

	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("encode the request: %v", err)
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(context.Background(), method, f.httpServer.URL+path, body)
	if err != nil {
		t.Fatalf("build the request: %v", err)
	}
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read the response of %s: %v", path, err)
	}
	return response.StatusCode, string(raw)
}

func (f *fixture) bootstrap(t *testing.T) {
	t.Helper()

	issued, err := auth.IssueBootstrapToken(context.Background(), f.db, time.Minute)
	if err != nil {
		t.Fatalf("issue the bootstrap token: %v", err)
	}
	status, body := f.do(t, f.guest, http.MethodPost, "/api/v1/bootstrap", map[string]string{
		"token":    issued.Token,
		"username": t0Actor,
		"password": t0Password,
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("bootstrap = %d (%s)", status, body)
	}
}

func (f *fixture) signIn(t *testing.T, client *http.Client, username string, password string) string {
	t.Helper()

	status, body := f.do(t, client, http.MethodPost, "/api/v1/session", map[string]string{
		"username": username,
		"password": password,
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("sign-in = %d (%s)", status, body)
	}
	var decoded struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("decode the sign-in response: %v", err)
	}
	if decoded.CSRFToken == "" {
		t.Fatal("the sign-in response carries no CSRF token")
	}
	return decoded.CSRFToken
}

func (f *fixture) createToken(t *testing.T, client *http.Client, csrf string) string {
	t.Helper()

	status, body := f.do(t, client, http.MethodPost, "/api/v1/tokens", map[string]string{"name": "t0"}, map[string]string{auth.CSRFTokenHeader: csrf})
	if status != http.StatusCreated {
		t.Fatalf("create the bearer token = %d (%s)", status, body)
	}
	var decoded struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("decode the token response: %v", err)
	}
	return decoded.Token
}

func bearerHeader(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func newClient(t *testing.T) *http.Client {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create a cookie jar: %v", err)
	}
	return &http.Client{Jar: jar, Timeout: 30 * time.Second}
}

func openMigrated(t *testing.T, database storetest.Database) *store.DB {
	t.Helper()

	db := database.Open(t)
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("migrate the %s database: %v", database.Engine, err)
	}
	return db
}

func count(t *testing.T, db *store.DB, query string, arguments ...any) int {
	t.Helper()

	var found int
	if err := db.SQL().QueryRowContext(context.Background(), db.Rebind(query), arguments...).Scan(&found); err != nil {
		t.Fatalf("count with %q: %v", query, err)
	}
	return found
}

func execute(t *testing.T, db *store.DB, query string, arguments ...any) {
	t.Helper()

	if _, err := db.SQL().ExecContext(context.Background(), db.Rebind(query), arguments...); err != nil {
		t.Fatalf("execute %q: %v", query, err)
	}
}

func expireThroughTheDatabaseClock(t *testing.T, db *store.DB, intentID string) {
	t.Helper()

	now, err := db.Now(context.Background())
	if err != nil {
		t.Fatalf("read the database clock: %v", err)
	}
	execute(t, db, "UPDATE target_intent SET lease_expires_at = ? WHERE intent_id = ?", now.Add(-time.Minute), intentID)
}

func intentRecord(t *testing.T, db *store.DB, intentID string) (string, int64, string) {
	t.Helper()

	var state, holder string
	var fence int64
	query := db.Rebind("SELECT state, fence, holder FROM target_intent WHERE intent_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, intentID).Scan(&state, &fence, &holder); err != nil {
		t.Fatalf("read the target intent: %v", err)
	}
	return state, fence, holder
}

func complete(t *testing.T, manager *attempt.Manager, agentID string, claimed attempt.Claimed) attempt.Decision {
	t.Helper()

	decision, err := manager.Result(context.Background(), attempt.ResultInput{
		AgentID:       agentID,
		AttemptID:     claimed.AttemptID,
		Fence:         claimed.Fence,
		Outcome:       effect.OutcomeObserved,
		Probe:         operation.ProbeUnitActive,
		ObservedState: effect.StateActive,
	})
	if err != nil {
		t.Fatalf("record the result: %v", err)
	}
	return decision
}

func dropDatabase(t *testing.T, database storetest.Database) {
	t.Helper()

	dsn := os.Getenv(storetest.PostgresDSNEnv)
	if database.Engine == store.EngineMySQL {
		dsn = os.Getenv(storetest.MySQLDSNEnv)
	}
	ctx := context.Background()
	admin, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open the server to withdraw %s: %v", database.Name, err)
	}
	defer func() { _ = admin.Close() }()
	if _, err := admin.SQL().ExecContext(ctx, "DROP DATABASE IF EXISTS "+database.Name); err != nil {
		t.Fatalf("withdraw the database %s: %v", database.Name, err)
	}
}

func openAttempt(ctx context.Context, dsn string) error {
	db, err := store.Open(ctx, dsn)
	if err != nil {
		return err
	}
	return db.Close()
}

func itoa(value int64) string {
	return strconv.FormatInt(value, 10)
}

func renderValue(value any) string {
	if value == nil {
		return ""
	}
	if moment, ok := value.(time.Time); ok {
		return moment.UTC().Format(time.RFC3339Nano)
	}
	if encoded, ok := value.([]byte); ok {
		return string(encoded)
	}
	return fmt.Sprintf("%v", value)
}
