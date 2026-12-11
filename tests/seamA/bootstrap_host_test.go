package seama_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/bootstrap"
	"github.com/jayyu-asl/OpenDataHub/internal/cli"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

type fakeHost struct {
	address     string
	fingerprint string
	listener    net.Listener

	mu        sync.Mutex
	commands  []string
	stdin     map[string][]byte
	accounts  map[string]string
	groups    map[string]string
	paths     map[string]string
	units     map[string]bool
	listing   string
	onListing func() string
	onStart   func(unit string)

	passwordAttempts int
	keyboardAttempts int
}

func newFakeHost(t *testing.T, authorized ssh.PublicKey, listing string) *fakeHost {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate the host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatalf("build the host signer: %v", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	host := &fakeHost{
		address:     listener.Addr().String(),
		fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
		listener:    listener,
		stdin:       map[string][]byte{},
		accounts:    map[string]string{"odh-manager": "odh-manager:x:1000:1000::/var/lib/odh-manager:/sbin/nologin"},
		groups:      map[string]string{"odh-manager": "odh-manager:x:1000:"},
		paths:       map[string]string{},
		units:       map[string]bool{},
		listing:     listing,
	}
	go host.serve(t, signer, authorized)
	return host
}

func (h *fakeHost) serve(t *testing.T, signer ssh.Signer, authorized ssh.PublicKey) {
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if authorized != nil && string(key.Marshal()) == string(authorized.Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("the presented key is not authorized")
		},
		PasswordCallback: func(_ ssh.ConnMetadata, _ []byte) (*ssh.Permissions, error) {
			h.mu.Lock()
			h.passwordAttempts++
			h.mu.Unlock()
			return nil, fmt.Errorf("password authentication is refused")
		},
		KeyboardInteractiveCallback: func(_ ssh.ConnMetadata, _ ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
			h.mu.Lock()
			h.keyboardAttempts++
			h.mu.Unlock()
			return nil, fmt.Errorf("keyboard-interactive authentication is refused")
		},
	}
	config.AddHostKey(signer)

	for {
		connection, err := h.listener.Accept()
		if err != nil {
			return
		}
		go h.handle(connection, config)
	}
}

func (h *fakeHost) handle(connection net.Conn, config *ssh.ServerConfig) {
	_, channels, requests, err := ssh.NewServerConn(connection, config)
	if err != nil {
		_ = connection.Close()
		return
	}
	go ssh.DiscardRequests(requests)

	for newChannel := range channels {
		if newChannel.ChannelType() != "session" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "only sessions are served")
			continue
		}
		channel, channelRequests, err := newChannel.Accept()
		if err != nil {
			return
		}
		go h.session(channel, channelRequests)
	}
}

func (h *fakeHost) session(channel ssh.Channel, requests <-chan *ssh.Request) {
	for request := range requests {
		if request.Type != "exec" {
			if request.WantReply {
				_ = request.Reply(false, nil)
			}
			continue
		}
		command := string(request.Payload[4:])
		if request.WantReply {
			_ = request.Reply(true, nil)
		}
		input, _ := io.ReadAll(channel)

		stdout, stderr, status := h.answer(command, input)
		if stdout != "" {
			_, _ = channel.Write([]byte(stdout))
		}
		if stderr != "" {
			_, _ = channel.Stderr().Write([]byte(stderr))
		}
		_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: uint32(status)}))
		_ = channel.Close()
		return
	}
}

func (h *fakeHost) answer(command string, input []byte) (string, string, int) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.commands = append(h.commands, command)
	h.stdin[command] = append(h.stdin[command], input...)

	argv := strings.Fields(command)
	if len(argv) >= 3 && argv[0] == entry.SudoPath && argv[1] == entry.NonInteractive && argv[2] == "--list" {
		if h.onListing != nil {
			return h.onListing(), "", 0
		}
		return h.listing, "", 0
	}

	if argv[0] == "/usr/bin/getent" && len(argv) == 3 {
		switch argv[1] {
		case "passwd":
			if record, present := h.accounts[argv[2]]; present {
				return record + "\n", "", 0
			}
			return "", "", 2
		case "group":
			if record, present := h.groups[argv[2]]; present {
				return record + "\n", "", 0
			}
			return "", "", 2
		}
	}

	if argv[0] == "/usr/bin/stat" && len(argv) == 4 {
		if state, present := h.paths[argv[3]]; present {
			return state + "\n", "", 0
		}
		return "", "stat: cannot statx: No such file or directory\n", 1
	}

	if argv[0] == "/usr/bin/systemctl" && len(argv) == 4 && argv[1] == "show" {
		if h.units[argv[2]] {
			return "LoadState=loaded\n", "", 0
		}
		return "LoadState=not-found\n", "", 0
	}

	if argv[0] == "/usr/bin/dd" {
		return "", "", 0
	}

	if len(argv) > 3 && argv[0] == entry.SudoPath && argv[1] == entry.NonInteractive && argv[2] == "-l" && argv[3] == "--" {
		return strings.Join(argv[4:], " ") + "\n", "", 0
	}

	if argv[0] == entry.SudoPath && argv[1] == entry.NonInteractive {
		return h.privileged(argv[2:])
	}

	return "", "bash: " + argv[0] + ": command not found\n", 127
}

func (h *fakeHost) privileged(argv []string) (string, string, int) {
	switch argv[0] {
	case entry.GroupaddPath:
		h.groups[argv[2]] = argv[2] + ":x:1500:"
		return "", "", 0
	case entry.UseraddPath:
		account := argv[len(argv)-1]
		h.accounts[account] = account + ":x:1500:1500::" + homeOf(argv) + ":" + entry.NologinShell
		return "", "", 0
	case entry.InstallPath:
		if len(argv) != 9 {
			return "", "install: unsupported argument vector\n", 1
		}
		if argv[1] == "-d" {
			h.paths[argv[8]] = argv[5] + ":" + argv[7] + ":" + strings.TrimLeft(argv[3], "0")
			return "", "", 0
		}
		h.paths[argv[8]] = argv[4] + ":" + argv[6] + ":" + strings.TrimLeft(argv[2], "0")
		return "", "", 0
	case entry.DnfPath:
		h.units["odh-agent-enroll.service"] = true
		h.units["odh-agent.service"] = true
		return "", "", 0
	case entry.SystemctlPath:
		if argv[1] == "start" {
			h.units[argv[2]] = true
			if h.onStart != nil {
				h.onStart(argv[2])
			}
		}
		return "", "", 0
	}
	return "", "sudo: " + argv[0] + ": command not found\n", 1
}

func homeOf(argv []string) string {
	for index, argument := range argv {
		if argument == "--home-dir" && index+1 < len(argv) {
			return argv[index+1]
		}
	}
	return ""
}

func (h *fakeHost) executed() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.commands...)
}

func (h *fakeHost) privilegedCommands() []string {
	found := make([]string, 0, len(h.commands))
	for _, command := range h.executed() {
		if !strings.HasPrefix(command, entry.SudoPath+" "+entry.NonInteractive+" ") {
			continue
		}
		if strings.HasSuffix(command, " --list") || strings.Contains(command, " -l -- ") {
			continue
		}
		found = append(found, command)
	}
	return found
}

func (h *fakeHost) staged(command string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return string(h.stdin[command])
}

func (h *fakeHost) authAttempts() (int, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.passwordAttempts, h.keyboardAttempts
}

func listingOf(emitted privilege.Emitted, omit ...string) string {
	omitted := map[string]bool{}
	for _, text := range omit {
		omitted[text] = true
	}

	manager, declared := emitted.List(rolemanifest.Manager)
	if !declared {
		return ""
	}

	lines := []string{"User odh-manager may run the following commands on node-a.example.test:"}
	for _, item := range manager.Entries {
		if omitted[item.Text()] {
			continue
		}
		lines = append(lines, "    (root) NOPASSWD: "+item.Text())
	}
	return strings.Join(lines, "\n") + "\n"
}

type bootstrapFixture struct {
	*fixture
	host   *fakeHost
	report func() (int, map[string]any, string)
}

func newBootstrapFixture(t *testing.T, db *store.DB, host *fakeHost, emitted privilege.Emitted, now func() time.Time, keyPath string) *bootstrapFixture {
	t.Helper()

	service, err := auth.New(auth.Options{
		DB:              db,
		SessionIdle:     30 * time.Second,
		SessionAbsolute: 2 * time.Minute,
		BootstrapTTL:    time.Minute,
		CookieSecure:    false,
		Epoch:           holdingEpoch{},
	})
	if err != nil {
		t.Fatalf("build the auth service: %v", err)
	}
	inventoryService, err := inventory.New(inventory.Options{DB: db, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: holdingEpoch{}})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: holdingEpoch{}, Attempts: attempts})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	manifestSource, err := os.ReadFile(roleManifestPath)
	if err != nil {
		t.Fatalf("read the role manifest: %v", err)
	}
	schemaSource, err := os.ReadFile(roleSchemaPath)
	if err != nil {
		t.Fatalf("read the role manifest schema: %v", err)
	}

	_, port, err := net.SplitHostPort(host.address)
	if err != nil {
		t.Fatalf("split the host address: %v", err)
	}
	number := 0
	if _, err := fmt.Sscanf(port, "%d", &number); err != nil {
		t.Fatalf("read the host port: %v", err)
	}

	bootstrapService, err := bootstrap.New(bootstrap.Options{
		DB:                 db,
		Epoch:              holdingEpoch{},
		Inventory:          inventoryService,
		Attempts:           attempts,
		Operations:         operations,
		Manifest:           manifest,
		Emitted:            emitted,
		SSHKeyPath:         keyPath,
		Port:               number,
		TrustAnchor:        "a-trust-anchor",
		RoleManifest:       manifestSource,
		RoleManifestSchema: schemaSource,
		EnrollmentPoll:     5 * time.Millisecond,
		EnrollmentWait:     time.Hour,
		Now:                now,
	})
	if err != nil {
		t.Fatalf("build the bootstrap service: %v", err)
	}

	registry := app.Registry(app.Dependencies{
		Store:     db,
		Auth:      service,
		Inventory: inventoryService,
		Operation: operations,
		Bootstrap: bootstrapService,
	})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &bootstrapFixture{
		fixture: &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts},
		host:    host,
	}
}

func writePrincipalKey(t *testing.T) string {
	t.Helper()

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate the principal key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(private, "odh-manager")
	if err != nil {
		t.Fatalf("marshal the principal key: %v", err)
	}
	path := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(path, pemBlock(block), 0o600); err != nil {
		t.Fatalf("write the principal key: %v", err)
	}
	return path
}

func principalPublicKey(t *testing.T, path string) ssh.PublicKey {
	t.Helper()

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the principal key: %v", err)
	}
	signer, err := ssh.ParsePrivateKey(source)
	if err != nil {
		t.Fatalf("parse the principal key: %v", err)
	}
	return signer.PublicKey()
}

func hostBootstrapPath(cluster, hostID string) string {
	return hostsPath(cluster) + "/" + hostID + "/bootstrap"
}

func executionPath(cluster, hostID string) string {
	return hostBootstrapPath(cluster, hostID) + "/execution"
}

func submitBootstrap(t *testing.T, f *bootstrapFixture, token, hostID, key string) string {
	t.Helper()

	response := submit(t, f.fixture, token, hostBootstrapPath(clusterA, hostID), map[string]any{"idempotency_key": key})
	if response.Status != http.StatusCreated {
		t.Fatalf("submit bootstrap = %d (%s)", response.Status, response.Raw)
	}
	return field(t, response, "operation_id")
}

func runBootstrap(t *testing.T, f *bootstrapFixture, token, hostID, operationID string) apiResponse {
	t.Helper()

	return submit(t, f.fixture, token, executionPath(clusterA, hostID), map[string]any{"operation_id": operationID})
}

func seedBootstrapHost(t *testing.T, f *bootstrapFixture, token, dnsName, fingerprint string) string {
	t.Helper()

	cluster := submit(t, f.fixture, token, clustersPath, map[string]any{"name": clusterA})
	if cluster.Status != http.StatusCreated {
		t.Fatalf("create cluster = %d (%s)", cluster.Status, cluster.Raw)
	}
	host := submit(t, f.fixture, token, hostsPath(clusterA), map[string]any{
		"dns_name":                 dnsName,
		"ssh_host_key_fingerprint": fingerprint,
	})
	if host.Status != http.StatusCreated {
		t.Fatalf("create host = %d (%s)", host.Status, host.Raw)
	}
	return field(t, host, "host_id")
}

func stepsOf(t *testing.T, report map[string]any) []map[string]any {
	t.Helper()

	list, ok := report["steps"].([]any)
	if !ok {
		t.Fatalf("steps = %v, want a list", report["steps"])
	}
	steps := make([]map[string]any, 0, len(list))
	for _, item := range list {
		steps = append(steps, object(t, item))
	}
	return steps
}

func stringsOf(t *testing.T, value any) []string {
	t.Helper()

	list, ok := value.([]any)
	if !ok {
		t.Fatalf("%v is not a list", value)
	}
	found := make([]string, 0, len(list))
	for _, item := range list {
		text, ok := item.(string)
		if !ok {
			t.Fatalf("%v is not a string", item)
		}
		found = append(found, text)
	}
	return found
}

func TestBootstrapPreparesAHostAndEnrollsItsAgentThroughTheApi(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newFakeHost(t, principalPublicKey(t, key), listingOf(emitted))
		f := newBootstrapFixture(t, db, host, emitted, nil, key)

		token := operatorToken(t, f.fixture)
		hostID := seedBootstrapHost(t, f, token, "localhost", host.fingerprint)
		host.onStart = func(unit string) {
			if unit == "odh-agent-enroll.service" {
				execute(t, db, store.Bind(db.Engine(), "UPDATE host SET state = ? WHERE host_id = ?"), inventory.StateEnrolled, hostID)
			}
		}

		operationID := submitBootstrap(t, f, token, hostID, "bootstrap-happy")
		response := runBootstrap(t, f, token, hostID, operationID)
		if response.Status != http.StatusOK {
			t.Fatalf("run bootstrap = %d (%s)", response.Status, response.Raw)
		}
		if response.Body["state"] != "completed" {
			t.Fatalf("operation state = %v, want completed (%s)", response.Body["state"], response.Raw)
		}

		steps := stepsOf(t, response.Body)
		if len(steps) != 5 {
			t.Fatalf("steps = %v, want the five bootstrap steps", steps)
		}
		for _, step := range steps {
			if step["outcome"] != "observed" || step["refusal_kind"] != "" {
				t.Fatalf("step %v did not complete", step)
			}
		}

		privileged := host.privilegedCommands()
		list, declared := emitted.List(rolemanifest.Manager)
		if !declared {
			t.Fatal("the emitted lists carry no manager's list")
		}
		for _, command := range privileged {
			argv := strings.Fields(command)
			text := strings.Join(argv[2:], " ")
			if !list.Admits(text) {
				t.Fatalf("the executed command %q is not an entry of the manager's list", command)
			}
		}

		wanted := []string{
			entry.SudoPath + " " + entry.NonInteractive + " " + entry.GroupaddPath + " --system odh-agent",
			entry.SudoPath + " " + entry.NonInteractive + " " + entry.UseraddPath + " --system --no-create-home --gid odh-agent --home-dir /var/lib/odh-agent --shell " + entry.NologinShell + " odh-agent",
			entry.SudoPath + " " + entry.NonInteractive + " " + entry.InstallPath + " -d -m 0700 -o odh-manager -g odh-manager /var/lib/odh-manager/bootstrap",
			entry.SudoPath + " " + entry.NonInteractive + " " + entry.InstallPath + " -d -m 0755 -o root -g root /etc/odh-agent/conf",
			entry.SudoPath + " " + entry.NonInteractive + " " + entry.InstallPath + " -d -m 0755 -o root -g root /etc/odh-agent/ca",
			entry.SudoPath + " " + entry.NonInteractive + " " + entry.InstallPath + " -d -m 0750 -o odh-agent -g odh-agent /var/lib/odh-agent",
			entry.SudoPath + " " + entry.NonInteractive + " " + entry.InstallPath + " -m 0400 -o odh-agent -g odh-agent /var/lib/odh-manager/bootstrap/enrollment-token /var/lib/odh-agent/enrollment-token",
			entry.SudoPath + " " + entry.NonInteractive + " " + entry.SystemctlPath + " start odh-agent-enroll.service",
			entry.SudoPath + " " + entry.NonInteractive + " " + entry.SystemctlPath + " start odh-agent.service",
		}
		executed := strings.Join(privileged, "\n")
		for _, command := range wanted {
			if !strings.Contains(executed, command) {
				t.Fatalf("the host never executed %q:\n%s", command, executed)
			}
		}

		staged := host.staged("/usr/bin/dd of=/var/lib/odh-manager/bootstrap/enrollment-token status=none")
		if staged == "" {
			t.Fatal("no enrollment token was staged")
		}
		var issued int
		if err := db.SQL().QueryRowContext(context.Background(), db.Rebind("SELECT count(*) FROM enrollment_token WHERE host_id = ?"), hostID).Scan(&issued); err != nil {
			t.Fatalf("count the enrollment tokens: %v", err)
		}
		if issued != 1 {
			t.Fatalf("enrollment tokens = %d, want one", issued)
		}

		configuration := host.staged("/usr/bin/dd of=/var/lib/odh-manager/bootstrap/agent.yaml status=none")
		for _, needle := range []string{"hostname: localhost", "role_manifest: /etc/odh-agent/conf/role-manifest.json", "ca_path: /etc/odh-agent/ca/ca.pem", "state_dir: /var/lib/odh-agent"} {
			if !strings.Contains(configuration, needle) {
				t.Fatalf("the staged Agent configuration carries no %q:\n%s", needle, configuration)
			}
		}

		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 5 {
			t.Fatalf("attempts = %d, want one per step", n)
		}
		if n := count(t, db, "SELECT count(*) FROM observation"); n < 5 {
			t.Fatalf("observations = %d, want one per completed step", n)
		}
		chain := auditChain(t, db)
		if len(auditsWithAction(chain, "attempt_issue")) != 5 {
			t.Fatalf("attempt_issue rows = %d, want five", len(auditsWithAction(chain, "attempt_issue")))
		}
		if len(auditsWithAction(chain, "intent_completed")) != 5 {
			t.Fatalf("intent_completed rows = %d, want five", len(auditsWithAction(chain, "intent_completed")))
		}
		if len(auditsWithAction(chain, "operation_submit")) != 1 {
			t.Fatalf("operation_submit rows = %d, want one", len(auditsWithAction(chain, "operation_submit")))
		}

		if password, keyboard := host.authAttempts(); password != 0 || keyboard != 0 {
			t.Fatalf("password attempts = %d, keyboard attempts = %d, want none", password, keyboard)
		}
	})
}

func TestAHostKeyThatDoesNotMatchTheInventoryFingerprintIsRefusedBeforeAnyEffect(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newFakeHost(t, principalPublicKey(t, key), listingOf(emitted))
		f := newBootstrapFixture(t, db, host, emitted, nil, key)

		token := operatorToken(t, f.fixture)
		hostID := seedBootstrapHost(t, f, token, "localhost", "SHA256:not-the-key-of-this-host")
		operationID := submitBootstrap(t, f, token, hostID, "bootstrap-pinned")

		response := runBootstrap(t, f, token, hostID, operationID)
		requireRefusal(t, response, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, response)
		if params["reason"] != bootstrap.ReasonHostKeyMismatch {
			t.Fatalf("reason = %v, want %q", params["reason"], bootstrap.ReasonHostKeyMismatch)
		}
		if commands := host.executed(); len(commands) != 0 {
			t.Fatalf("executed commands = %v, want none", commands)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none", n)
		}
		if n := count(t, db, "SELECT count(*) FROM target_intent WHERE state <> 'not_run'"); n != 0 {
			t.Fatalf("claimed intents = %d, want none", n)
		}
	})
}

func TestAnEffectivePrivilegeGapStopsTheBootstrapBeforeTheFirstChange(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		missing := entry.InstallPath + " -m 0400 -o odh-agent -g odh-agent /var/lib/odh-manager/bootstrap/enrollment-token /var/lib/odh-agent/enrollment-token"
		key := writePrincipalKey(t)
		host := newFakeHost(t, principalPublicKey(t, key), listingOf(emitted, missing))
		f := newBootstrapFixture(t, db, host, emitted, nil, key)

		token := operatorToken(t, f.fixture)
		hostID := seedBootstrapHost(t, f, token, "localhost", host.fingerprint)
		operationID := submitBootstrap(t, f, token, hostID, "bootstrap-gap")

		response := runBootstrap(t, f, token, hostID, operationID)
		if response.Status != http.StatusOK {
			t.Fatalf("run bootstrap = %d (%s)", response.Status, response.Raw)
		}
		if response.Body["refused"] != bootstrap.ReasonPrivilegesMissing {
			t.Fatalf("refused = %v, want %q", response.Body["refused"], bootstrap.ReasonPrivilegesMissing)
		}

		reported := stringsOf(t, response.Body["missing_privileges"])
		if len(reported) != 1 || reported[0] != missing {
			t.Fatalf("missing privileges = %v, want the one line the host lacks", reported)
		}

		for _, command := range host.executed() {
			if strings.HasPrefix(command, entry.SudoPath+" "+entry.NonInteractive+" ") && !strings.HasSuffix(command, " --list") {
				t.Fatalf("the host executed %q before the gap was reported", command)
			}
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 1 {
			t.Fatalf("attempts = %d, want only the refused first step", n)
		}
		if n := count(t, db, "SELECT count(*) FROM target_intent WHERE state = 'failed'"); n != 1 {
			t.Fatalf("failed intents = %d, want the refused first step", n)
		}
		if n := count(t, db, "SELECT count(*) FROM target_intent WHERE state = 'cancelled'"); n != 4 {
			t.Fatalf("cancelled intents = %d, want the four steps that never ran", n)
		}

		chain := auditChain(t, db)
		refused := requireLastAudit(t, chain, "intent_failed")
		recorded, ok := refused.Detail["missing_privileges"].([]any)
		if !ok || len(recorded) != 1 || recorded[0] != missing {
			t.Fatalf("audit detail = %s, want the missing line", detailText(t, refused))
		}
		if refused.Detail["refusal_kind"] != "policy_refused" {
			t.Fatalf("refusal kind = %v, want policy_refused", refused.Detail["refusal_kind"])
		}
	})
}

func TestAHostWhoseListLosesAnEntryBetweenTwoStepsIsRefusedBeforeTheSecondStepRuns(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		lost := entry.InstallPath + " -d -m 0700 -o odh-manager -g odh-manager /var/lib/odh-manager/bootstrap"
		key := writePrincipalKey(t)
		host := newFakeHost(t, principalPublicKey(t, key), listingOf(emitted))
		reads := 0
		host.onListing = func() string {
			reads++
			if reads == 1 {
				return listingOf(emitted)
			}
			return listingOf(emitted, lost)
		}
		f := newBootstrapFixture(t, db, host, emitted, nil, key)

		token := operatorToken(t, f.fixture)
		hostID := seedBootstrapHost(t, f, token, "localhost", host.fingerprint)
		host.onStart = func(unit string) {
			if unit == "odh-agent-enroll.service" {
				execute(t, db, store.Bind(db.Engine(), "UPDATE host SET state = ? WHERE host_id = ?"), inventory.StateEnrolled, hostID)
			}
		}
		operationID := submitBootstrap(t, f, token, hostID, "bootstrap-loses-an-entry")

		response := runBootstrap(t, f, token, hostID, operationID)
		if response.Status != http.StatusOK {
			t.Fatalf("run bootstrap = %d (%s)", response.Status, response.Raw)
		}
		if response.Body["refused"] != bootstrap.ReasonPrivilegesMissing {
			t.Fatalf("refused = %v, want %q (%s)", response.Body["refused"], bootstrap.ReasonPrivilegesMissing, response.Raw)
		}

		steps := stepsOf(t, response.Body)
		if len(steps) != 2 {
			t.Fatalf("steps = %v, want the applied principals step and the refused directories step", steps)
		}
		if steps[0]["step"] != bootstrap.StepAccounts || steps[0]["outcome"] != "observed" {
			t.Fatalf("the first step = %v, want the applied principals step", steps[0])
		}
		if steps[1]["step"] != bootstrap.StepDirectories || steps[1]["outcome"] != "failed" || steps[1]["refusal_kind"] != "policy_refused" {
			t.Fatalf("the second step = %v, want the refused directories step", steps[1])
		}
		reported := stringsOf(t, steps[1]["missing_privileges"])
		if len(reported) != 1 || reported[0] != lost {
			t.Fatalf("missing privileges = %v, want the entry the host lost", reported)
		}
		for _, command := range host.privilegedCommands() {
			if strings.Contains(command, entry.InstallPath+" -d") {
				t.Fatalf("the host executed %q although the listing no longer covers it", command)
			}
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 2 {
			t.Fatalf("attempts = %d, want one attempt per step", n)
		}
	})
}

func TestBootstrapMutatesNothingWithoutAnApprovedRecord(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newFakeHost(t, principalPublicKey(t, key), listingOf(emitted))
		f := newBootstrapFixture(t, db, host, emitted, nil, key)

		token := operatorToken(t, f.fixture)
		hostID := seedBootstrapHost(t, f, token, "localhost", host.fingerprint)

		absent := runBootstrap(t, f, token, hostID, "op-absent")
		requireRefusal(t, absent, http.StatusNotFound, api.CodeNotFound)

		operationID := submitBootstrap(t, f, token, hostID, "bootstrap-cancelled")
		cancelled := submit(t, f.fixture, token, "/api/v1/clusters/"+clusterA+"/operations/"+operationID+"/cancel", map[string]any{})
		if cancelled.Status != http.StatusOK {
			t.Fatalf("cancel = %d (%s)", cancelled.Status, cancelled.Raw)
		}

		response := runBootstrap(t, f, token, hostID, operationID)
		if response.Status != http.StatusOK {
			t.Fatalf("run bootstrap = %d (%s)", response.Status, response.Raw)
		}
		if len(stepsOf(t, response.Body)) != 0 {
			t.Fatalf("steps = %v, want none for a cancelled operation", response.Body["steps"])
		}
		if commands := host.executed(); len(commands) != 0 {
			t.Fatalf("executed commands = %v, want none", commands)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none", n)
		}
	})
}

func TestAnExpiredEnrollmentTokenIsReissuedAndNeverExtended(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newFakeHost(t, principalPublicKey(t, key), listingOf(emitted))
		base := time.Now().UTC()
		var mu sync.Mutex
		calls := 0
		now := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			calls++
			return base.Add(time.Duration(calls) * 30 * time.Minute)
		}
		f := newBootstrapFixture(t, db, host, emitted, now, key)

		token := operatorToken(t, f.fixture)
		hostID := seedBootstrapHost(t, f, token, "localhost", host.fingerprint)
		operationID := submitBootstrap(t, f, token, hostID, "bootstrap-expiry")

		response := runBootstrap(t, f, token, hostID, operationID)
		if response.Status != http.StatusOK {
			t.Fatalf("run bootstrap = %d (%s)", response.Status, response.Raw)
		}
		if response.Body["refused"] != bootstrap.ReasonEnrollmentTokens {
			t.Fatalf("refused = %v, want %q", response.Body["refused"], bootstrap.ReasonEnrollmentTokens)
		}

		rows, err := db.SQL().QueryContext(context.Background(), db.Rebind("SELECT token_id, token_hash, created_at, expires_at FROM enrollment_token WHERE host_id = ? ORDER BY created_at"), hostID)
		if err != nil {
			t.Fatalf("read the enrollment tokens: %v", err)
		}
		defer func() { _ = rows.Close() }()

		type issued struct {
			id      string
			hash    string
			created time.Time
			expires time.Time
		}
		var tokens []issued
		for rows.Next() {
			var record issued
			if err := rows.Scan(&record.id, &record.hash, &record.created, &record.expires); err != nil {
				t.Fatalf("read an enrollment token: %v", err)
			}
			tokens = append(tokens, record)
		}
		if len(tokens) != bootstrap.MaxEnrollmentTokens {
			t.Fatalf("issued tokens = %d, want one per attempt", len(tokens))
		}

		seen := map[string]bool{}
		for _, record := range tokens {
			if seen[record.hash] {
				t.Fatal("two attempts shared one enrollment token")
			}
			seen[record.hash] = true
			lifetime := record.expires.Sub(record.created)
			if lifetime < 59*time.Minute || lifetime > 61*time.Minute {
				t.Fatalf("token lifetime = %s, want the frozen sixty minutes", lifetime)
			}
		}

		placements := 0
		for _, command := range host.executed() {
			if strings.HasSuffix(command, "/var/lib/odh-manager/bootstrap/enrollment-token /var/lib/odh-agent/enrollment-token") {
				placements++
			}
		}
		if placements != bootstrap.MaxEnrollmentTokens {
			t.Fatalf("token placements = %d, want one per issued token", placements)
		}
	})
}

func TestTheCommandLineSubmitsAndRunsABootstrap(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newFakeHost(t, principalPublicKey(t, key), listingOf(emitted))
		f := newBootstrapFixture(t, db, host, emitted, nil, key)

		token := operatorToken(t, f.fixture)
		hostID := seedBootstrapHost(t, f, token, "localhost", host.fingerprint)
		host.onStart = func(unit string) {
			if unit == "odh-agent-enroll.service" {
				execute(t, db, store.Bind(db.Engine(), "UPDATE host SET state = ? WHERE host_id = ?"), inventory.StateEnrolled, hostID)
			}
		}

		out := &strings.Builder{}
		errOut := &strings.Builder{}
		if err := cliExecute(t, []string{
			"createHostBootstrap",
			"--cluster", clusterA,
			"--host", hostID,
			"--body", `{"idempotency_key":"bootstrap-cli"}`,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, out, errOut); err != nil {
			t.Fatalf("createHostBootstrap: %v (%s)", err, errOut.String())
		}
		operationID := jsonField(t, out.String(), "operation_id")
		if operationID == "" {
			t.Fatalf("createHostBootstrap output = %s", out.String())
		}

		runOut := &strings.Builder{}
		runErr := &strings.Builder{}
		if err := cliExecute(t, []string{
			"runHostBootstrap",
			"--cluster", clusterA,
			"--host", hostID,
			"--body", `{"operation_id":"` + operationID + `"}`,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, runOut, runErr); err != nil {
			t.Fatalf("runHostBootstrap: %v (%s)", err, runErr.String())
		}
		if !strings.Contains(runOut.String(), `"state":"completed"`) {
			t.Fatalf("runHostBootstrap output = %s", runOut.String())
		}
	})
}

func pemBlock(block *pem.Block) []byte {
	return pem.EncodeToMemory(block)
}

func cliExecute(t *testing.T, arguments []string, out io.Writer, errOut io.Writer) error {
	t.Helper()
	return cli.Execute(arguments, out, errOut)
}

func jsonField(t *testing.T, document, name string) string {
	t.Helper()

	var decoded map[string]any
	if err := json.Unmarshal([]byte(document), &decoded); err != nil {
		t.Fatalf("output %q is not JSON: %v", document, err)
	}
	value, _ := decoded[name].(string)
	return value
}

func TestACallerCannotShapeThePlanOfABootstrapOperation(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newFakeHost(t, principalPublicKey(t, key), listingOf(emitted))
		f := newBootstrapFixture(t, db, host, emitted, nil, key)

		token := operatorToken(t, f.fixture)
		hostID := seedBootstrapHost(t, f, token, "localhost", host.fingerprint)

		plan := map[string]any{
			"steps": []any{
				map[string]any{
					"name": "accounts",
					"targets": []any{map[string]any{
						"ref":           "agent/localhost/accounts",
						"desired_state": "present",
						"probe":         "account_present",
						"effect_class":  "non_retryable",
					}},
				},
			},
		}
		submitted := submit(t, f.fixture, token, "/api/v1/clusters/"+clusterA+"/operations", map[string]any{
			"idempotency_key": "shaped-bootstrap",
			"kind":            bootstrap.Kind,
			"plan":            plan,
		})
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit the shaped operation = %d (%s)", submitted.Status, submitted.Raw)
		}

		response := runBootstrap(t, f, token, hostID, field(t, submitted, "operation_id"))
		requireRefusal(t, response, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, response)
		if params["reason"] != bootstrap.ReasonOperationHost {
			t.Fatalf("reason = %v, want %q", params["reason"], bootstrap.ReasonOperationHost)
		}
		if commands := host.executed(); len(commands) != 0 {
			t.Fatalf("executed commands = %v, want none", commands)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none", n)
		}
	})
}
