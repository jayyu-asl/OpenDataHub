package seama_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/roleprep"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

type fakeMount struct {
	target      string
	source      string
	fstype      string
	availableKB int64
}

type roleHost struct {
	address     string
	fingerprint string
	listener    net.Listener

	mu        sync.Mutex
	nextID    int
	commands  []string
	accounts  map[string]string
	groups    map[string]string
	paths     map[string]string
	exists    map[string]bool
	mounts    []fakeMount
	listing   string
	onListing func() string
	failures  map[string]string
	refusals  map[string]bool
}

func newRoleHost(t *testing.T, authorized ssh.PublicKey, listing string) *roleHost {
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

	host := &roleHost{
		address:     listener.Addr().String(),
		fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
		listener:    listener,
		accounts: map[string]string{
			"odh-manager": "odh-manager:x:1000:1000::/var/lib/odh-manager:/sbin/nologin",
		},
		groups:   map[string]string{"odh-manager": "odh-manager:x:1000:"},
		paths:    map[string]string{},
		exists:   map[string]bool{},
		refusals: map[string]bool{},
		mounts:   []fakeMount{{target: "/", source: "/dev/sda1", fstype: "xfs", availableKB: 20480000}},
		listing:  listing,
		failures: map[string]string{},
	}
	go host.serve(signer, authorized)
	return host
}

func (h *roleHost) serve(signer ssh.Signer, authorized ssh.PublicKey) {
	config := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if authorized != nil && string(key.Marshal()) == string(authorized.Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("the presented key is not authorized")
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

func (h *roleHost) handle(connection net.Conn, config *ssh.ServerConfig) {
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

func (h *roleHost) session(channel ssh.Channel, requests <-chan *ssh.Request) {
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

func (h *roleHost) answer(command string, input []byte) (string, string, int) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.commands = append(h.commands, command)
	argv := strings.Fields(command)

	if len(argv) >= 3 && argv[0] == entry.SudoPath && argv[1] == entry.NonInteractive && argv[2] == "--list" {
		if h.onListing != nil {
			return h.onListing(), "", 0
		}
		return h.listing, "", 0
	}
	if argv[0] == "/usr/bin/getent" {
		return h.getent(argv)
	}
	if argv[0] == "/usr/bin/stat" && len(argv) == 4 {
		if state, present := h.paths[argv[3]]; present {
			return state + "\n", "", 0
		}
		return "", "stat: cannot statx: No such file or directory\n", 1
	}
	if argv[0] == "/usr/bin/findmnt" {
		return h.findmnt(argv)
	}
	if argv[0] == "/usr/bin/df" {
		return h.df(), "", 0
	}
	if h.probing(argv) {
		return h.probe(argv)
	}
	if argv[0] == entry.SudoPath && len(argv) > 2 && argv[1] == entry.NonInteractive {
		return h.privileged(argv[2:])
	}
	return "", "bash: " + argv[0] + ": command not found\n", 127
}

func (h *roleHost) probing(argv []string) bool {
	return len(argv) > 3 && argv[0] == entry.SudoPath && argv[1] == entry.NonInteractive && argv[2] == "-l" && argv[3] == "--"
}

func (h *roleHost) probe(argv []string) (string, string, int) {
	if refused := h.refusals[argv[4]]; refused {
		return "", "sudo: a password is required\n", 1
	}
	return strings.Join(argv[4:], " ") + "\n", "", 0
}

func (h *roleHost) getent(argv []string) (string, string, int) {
	if len(argv) < 2 {
		return "", "getent: missing database\n", 1
	}
	records := h.accounts
	if argv[1] == "group" {
		records = h.groups
	}
	if len(argv) == 2 {
		names := make([]string, 0, len(records))
		for name := range records {
			names = append(names, name)
		}
		sort.Strings(names)
		lines := make([]string, 0, len(names))
		for _, name := range names {
			lines = append(lines, records[name])
		}
		if len(lines) == 0 {
			return "", "", 2
		}
		return strings.Join(lines, "\n") + "\n", "", 0
	}
	if len(argv) != 3 {
		return "", "getent: unsupported argument vector\n", 1
	}
	if record, present := records[argv[2]]; present {
		return record + "\n", "", 0
	}
	return "", "", 2
}

func (h *roleHost) findmnt(argv []string) (string, string, int) {
	target := ""
	for index, argument := range argv {
		if argument == "--target" && index+1 < len(argv) {
			target = argv[index+1]
		}
	}
	if target != "" {
		if !h.exists[target] && h.paths[target] == "" {
			return "", "findmnt: can't access " + target + "\n", 1
		}
		best := ""
		for _, mount := range h.mounts {
			if target == mount.target || mount.target == "/" || strings.HasPrefix(target, mount.target+"/") {
				if len(mount.target) > len(best) {
					best = mount.target
				}
			}
		}
		if best == "" {
			return "", "findmnt: no mount contains " + target + "\n", 1
		}
		fstype := ""
		for _, mount := range h.mounts {
			if mount.target == best {
				fstype = mount.fstype
			}
		}
		return best + " " + fstype + "\n", "", 0
	}

	lines := make([]string, 0, len(h.mounts))
	for _, mount := range h.mounts {
		lines = append(lines, mount.target+" "+mount.source+" "+mount.fstype)
	}
	return strings.Join(lines, "\n") + "\n", "", 0
}

func (h *roleHost) df() string {
	lines := []string{"Filesystem     1024-blocks    Used Available Capacity Mounted on"}
	for _, mount := range h.mounts {
		lines = append(lines, fmt.Sprintf("%-14s %11d %6d %9d %8s %s", mount.source, mount.availableKB*2, mount.availableKB, mount.availableKB, "50%", mount.target))
	}
	return strings.Join(lines, "\n") + "\n"
}

func (h *roleHost) privileged(argv []string) (string, string, int) {
	if stderr, failing := h.failures[argv[0]]; failing {
		return "", stderr, 1
	}
	switch argv[0] {
	case entry.GroupaddPath:
		h.nextID++
		h.groups[argv[2]] = argv[2] + ":x:" + strconv.Itoa(1500+h.nextID) + ":"
		return "", "", 0
	case entry.UseraddPath:
		account := argv[len(argv)-1]
		h.nextID++
		h.accounts[account] = account + ":x:" + strconv.Itoa(1500+h.nextID) + ":" + groupIDOf(h.groups, argv) + "::" + homeOf(argv) + ":" + entry.NologinShell
		return "", "", 0
	case entry.InstallPath:
		if len(argv) != 9 {
			return "", "install: unsupported argument vector\n", 1
		}
		if argv[1] == "-d" {
			h.paths[argv[8]] = argv[5] + ":" + argv[7] + ":" + strings.TrimLeft(argv[3], "0")
			h.exists[argv[8]] = true
			return "", "", 0
		}
		h.paths[argv[8]] = argv[4] + ":" + argv[6] + ":" + strings.TrimLeft(argv[2], "0")
		return "", "", 0
	}
	return "", "sudo: " + argv[0] + ": command not found\n", 1
}

func groupIDOf(groups map[string]string, argv []string) string {
	for index, argument := range argv {
		if argument == "--gid" && index+1 < len(argv) {
			if record, present := groups[argv[index+1]]; present {
				fields := strings.Split(record, ":")
				if len(fields) > 2 {
					return fields[2]
				}
			}
		}
	}
	return "1500"
}

func (h *roleHost) executed() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.commands...)
}

func (h *roleHost) privilegedCommands() []string {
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

func (h *roleHost) account(name, record string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.accounts[name] = record
}

func (h *roleHost) group(name, record string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.groups[name] = record
}

func (h *roleHost) path(path, state string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.paths[path] = state
	h.exists[path] = true
}

func (h *roleHost) state(path string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.paths[path]
}

func (h *roleHost) failOn(command, stderr string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.failures[command] = stderr
}

func (h *roleHost) refuseOn(command string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refusals[command] = true
}

func (h *roleHost) directory(path string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.exists[path] = true
}

func (h *roleHost) mount(mount fakeMount) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.mounts = append(h.mounts, mount)
}

func (h *roleHost) unmount(target string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	kept := make([]fakeMount, 0, len(h.mounts))
	for _, mount := range h.mounts {
		if mount.target != target {
			kept = append(kept, mount)
		}
	}
	h.mounts = kept
}

type rolePreparationFixture struct {
	*fixture
	host *roleHost
}

func newRolePreparationFixture(t *testing.T, db *store.DB, host *roleHost, emitted privilege.Emitted, keyPath string) *rolePreparationFixture {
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

	_, port, err := net.SplitHostPort(host.address)
	if err != nil {
		t.Fatalf("split the host address: %v", err)
	}
	number := 0
	if _, err := fmt.Sscanf(port, "%d", &number); err != nil {
		t.Fatalf("read the host port: %v", err)
	}

	rolePreparation, err := roleprep.New(roleprep.Options{
		DB:         db,
		Epoch:      holdingEpoch{},
		Inventory:  inventoryService,
		Attempts:   attempts,
		Operations: operations,
		Manifest:   manifest,
		Emitted:    emitted,
		SSHKeyPath: keyPath,
		Port:       number,
	})
	if err != nil {
		t.Fatalf("build the role preparation service: %v", err)
	}

	registry := app.Registry(app.Dependencies{
		Store:     db,
		Auth:      service,
		Inventory: inventoryService,
		Operation: operations,
		RolePrep:  rolePreparation,
	})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &rolePreparationFixture{
		fixture: &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts},
		host:    host,
	}
}

func rolePreparationPath(cluster, hostID string) string {
	return hostsPath(cluster) + "/" + hostID + "/role-preparation"
}

func rolePreparationExecutionPath(cluster, hostID string) string {
	return rolePreparationPath(cluster, hostID) + "/execution"
}

func roleDataPathsPath(cluster, hostID string) string {
	return hostsPath(cluster) + "/" + hostID + "/role-data-paths"
}

func seedRoleHost(t *testing.T, f *rolePreparationFixture, token, dnsName, fingerprint string, roles []map[string]any) string {
	t.Helper()

	cluster := submit(t, f.fixture, token, clustersPath, map[string]any{"name": clusterA})
	if cluster.Status != http.StatusCreated {
		t.Fatalf("create cluster = %d (%s)", cluster.Status, cluster.Raw)
	}
	intended := make([]any, 0, len(roles))
	for _, role := range roles {
		intended = append(intended, role)
	}
	host := submit(t, f.fixture, token, hostsPath(clusterA), map[string]any{
		"dns_name":                 dnsName,
		"ssh_host_key_fingerprint": fingerprint,
		"intended_roles":           intended,
	})
	if host.Status != http.StatusCreated {
		t.Fatalf("create host = %d (%s)", host.Status, host.Raw)
	}
	return field(t, host, "host_id")
}

func submitRolePreparation(t *testing.T, f *rolePreparationFixture, token, hostID, key string) map[string]string {
	t.Helper()

	response := submit(t, f.fixture, token, rolePreparationPath(clusterA, hostID), map[string]any{"idempotency_key": key})
	if response.Status != http.StatusCreated {
		t.Fatalf("submit role preparation = %d (%s)", response.Status, response.Raw)
	}
	operations, ok := response.Body["operations"].([]any)
	if !ok || len(operations) == 0 {
		t.Fatalf("submitted operations = %s", response.Raw)
	}
	submitted := map[string]string{}
	for _, item := range operations {
		record := object(t, item)
		identifier, _ := record["operation_id"].(string)
		if identifier == "" {
			t.Fatalf("submitted operation carries no identifier: %s", response.Raw)
		}
		plan, _ := record["plan"].(map[string]any)
		steps, _ := plan["steps"].([]any)
		if len(steps) == 0 {
			t.Fatalf("submitted operation carries no step: %s", response.Raw)
		}
		name, _ := steps[0].(map[string]any)["name"].(string)
		parts := strings.Split(name, "/")
		if len(parts) < 2 {
			t.Fatalf("submitted step %q names no role", name)
		}
		submitted[parts[1]] = identifier
	}
	return submitted
}

func runRole(t *testing.T, f *rolePreparationFixture, token, hostID string, submitted map[string]string, role string) map[string]any {
	t.Helper()

	identifier, declared := submitted[role]
	if !declared {
		t.Fatalf("no operation was submitted for %s: %v", role, submitted)
	}
	response := runRolePreparation(t, f, token, hostID, identifier)
	if response.Status != http.StatusOK {
		t.Fatalf("run role preparation = %d (%s)", response.Status, response.Raw)
	}
	return response.Body
}

func runRolePreparation(t *testing.T, f *rolePreparationFixture, token, hostID, operationID string) apiResponse {
	t.Helper()

	return submit(t, f.fixture, token, rolePreparationExecutionPath(clusterA, hostID), map[string]any{"operation_id": operationID})
}

func putRoleDataPath(t *testing.T, f *rolePreparationFixture, token, hostID string, body map[string]any) apiResponse {
	t.Helper()

	return f.do(t, newClient(t), http.MethodPut, roleDataPathsPath(clusterA, hostID), body, bearer(token))
}

func stepReportOf(t *testing.T, report map[string]any, step string) map[string]any {
	t.Helper()

	for _, item := range stepsOf(t, report) {
		if item["step"] == step {
			return item
		}
	}
	t.Fatalf("the report carries no step %q: %v", step, report["steps"])
	return nil
}

func sudoLine(argv ...string) string {
	return entry.SudoPath + " " + entry.NonInteractive + " " + strings.Join(argv, " ")
}

func forbiddenRepairs(commands []string) []string {
	forbidden := []string{"usermod", "chgrp", "chown", "chmod", "groupmod", "passwd"}
	found := make([]string, 0)
	for _, command := range commands {
		for _, name := range forbidden {
			if strings.Contains(command, "/"+name+" ") || strings.HasSuffix(command, "/"+name) {
				found = append(found, command)
			}
		}
	}
	return found
}

func TestRolePreparationCreatesAccountsHomesAndDeclaredPathsOnlyWhenAbsent(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
			{"role": "zookeeper-voter", "instance": "zk1"},
		})

		submitted := submitRolePreparation(t, f, token, hostID, "role-preparation-happy")
		if len(submitted) != 2 {
			t.Fatalf("submitted operations = %v, want one per placed role instance", submitted)
		}

		steps := []map[string]any{}
		for _, role := range []string{"namenode", "zookeeper-voter"} {
			report := runRole(t, f, token, hostID, submitted, role)
			if report["state"] != "completed" {
				t.Fatalf("the %s operation state = %v, want completed", role, report["state"])
			}
			steps = append(steps, stepsOf(t, report)...)
		}
		if len(steps) != 5 {
			t.Fatalf("steps = %v, want accounts, homes and paths for one role and accounts and paths for the other", steps)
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
			if !list.Admits(strings.Join(argv[2:], " ")) {
				t.Fatalf("the executed command %q is not an entry of the manager's list", command)
			}
		}

		wanted := []string{
			sudoLine(entry.GroupaddPath, "--system", "odh-hdfs"),
			sudoLine(entry.UseraddPath, "--system", "--no-create-home", "--gid", "odh-hdfs", "--home-dir", "/var/lib/odh-hdfs", "--shell", entry.NologinShell, "odh-hdfs"),
			sudoLine(entry.InstallPath, "-d", "-m", "0750", "-o", "odh-hdfs", "-g", "odh-hdfs", "/var/lib/odh-hdfs"),
			sudoLine(entry.InstallPath, "-d", "-m", "0755", "-o", "root", "-g", "root", "/etc/hadoop/namenode/conf"),
			sudoLine(entry.InstallPath, "-d", "-m", "0750", "-o", "odh-hdfs", "-g", "odh-hdfs", "/var/log/odh-hdfs"),
			sudoLine(entry.GroupaddPath, "--system", "odh-zookeeper"),
			sudoLine(entry.UseraddPath, "--system", "--no-create-home", "--gid", "odh-zookeeper", "--home-dir", "/var/lib/odh-zookeeper", "--shell", entry.NologinShell, "odh-zookeeper"),
			sudoLine(entry.InstallPath, "-d", "-m", "0755", "-o", "root", "-g", "root", "/etc/zookeeper/zookeeper-voter/conf"),
			sudoLine(entry.InstallPath, "-d", "-m", "0750", "-o", "odh-zookeeper", "-g", "odh-zookeeper", "/var/log/odh-zookeeper"),
		}
		executed := strings.Join(privileged, "\n")
		for _, command := range wanted {
			if !strings.Contains(executed, command) {
				t.Fatalf("the host never executed %q:\n%s", command, executed)
			}
		}
		if strings.Contains(executed, "/var/lib/odh-zookeeper\n") || strings.Contains(executed, "-g odh-zookeeper /var/lib/odh-zookeeper") {
			t.Fatalf("a role that requires no home gained one:\n%s", executed)
		}
		if repairs := forbiddenRepairs(host.executed()); len(repairs) != 0 {
			t.Fatalf("the host ran a repair command: %v", repairs)
		}

		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 5 {
			t.Fatalf("attempts = %d, want one per step", n)
		}
		chain := auditChain(t, db)
		if len(auditsWithAction(chain, "attempt_issue")) != 5 {
			t.Fatalf("attempt_issue rows = %d, want five", len(auditsWithAction(chain, "attempt_issue")))
		}
		if len(auditsWithAction(chain, "intent_completed")) != 5 {
			t.Fatalf("intent_completed rows = %d, want five", len(auditsWithAction(chain, "intent_completed")))
		}
	})
}

func TestAnExistingAccountIsReusedUntouchedAndItsMissingHomeIsReported(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		host.group("odh-hdfs", "odh-hdfs:x:1500:")
		host.account("odh-hdfs", "odh-hdfs:x:1500:1500::/var/lib/odh-hdfs:"+entry.NologinShell)
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
			{"role": "zookeeper-voter", "instance": "zk1"},
		})

		submitted := submitRolePreparation(t, f, token, hostID, "role-preparation-existing")
		report := runRole(t, f, token, hostID, submitted, "namenode")

		accounts := stepReportOf(t, report, "accounts/namenode/"+clusterA+"-namenode-nn1")
		if accounts["outcome"] != "observed" {
			t.Fatalf("the reused account was not admitted: %v", accounts)
		}
		homes := stepReportOf(t, report, "homes/namenode/"+clusterA+"-namenode-nn1")
		if homes["outcome"] != "failed" || homes["reason"] != roleprep.ReasonHomeAbsent {
			t.Fatalf("the missing home was not reported: %v", homes)
		}

		for _, command := range host.privilegedCommands() {
			if strings.Contains(command, "odh-hdfs") && (strings.Contains(command, entry.UseraddPath) || strings.Contains(command, entry.GroupaddPath) || strings.Contains(command, "/var/lib/odh-hdfs")) {
				t.Fatalf("the existing account or its home was touched: %q", command)
			}
		}

		other := runRole(t, f, token, hostID, submitted, "zookeeper-voter")
		if other["state"] != "completed" {
			t.Fatalf("the unrelated role did not stay available: %v", other)
		}
		zookeeper := stepReportOf(t, other, "paths/zookeeper-voter/"+clusterA+"-zookeeper-voter-zk1")
		if zookeeper["outcome"] != "observed" {
			t.Fatalf("the unrelated role did not stay available: %v", zookeeper)
		}
		if n := count(t, db, "SELECT count(*) FROM target_intent WHERE state = 'cancelled'"); n != 1 {
			t.Fatalf("cancelled intents = %d, want only the paths step of the refused role", n)
		}
		if repairs := forbiddenRepairs(host.executed()); len(repairs) != 0 {
			t.Fatalf("the host ran a repair command: %v", repairs)
		}
	})
}

func TestAnAccountThatConflictsWithTheManifestIsReportedAndNeverRepaired(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		host.group("odh-hdfs", "odh-hdfs:x:1500:")
		host.account("odh-hdfs", "odh-hdfs:x:1500:1500::/home/odh-hdfs:/bin/bash")
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
		})

		submitted := submitRolePreparation(t, f, token, hostID, "role-preparation-conflict")
		response := apiResponse{Body: runRole(t, f, token, hostID, submitted, "namenode")}

		accounts := stepReportOf(t, response.Body, "accounts/namenode/"+clusterA+"-namenode-nn1")
		if accounts["outcome"] != "failed" || accounts["reason"] != roleprep.ReasonAccountConflict {
			t.Fatalf("the conflicting account was not refused: %v", accounts)
		}
		if commands := host.privilegedCommands(); len(commands) != 0 {
			t.Fatalf("the host executed %v for a conflicting account", commands)
		}
	})
}

func TestAUidAnotherAccountAlreadyHoldsIsRefused(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		host.group("odh-hdfs", "odh-hdfs:x:1500:")
		host.account("odh-hdfs", "odh-hdfs:x:1500:1500::/var/lib/odh-hdfs:"+entry.NologinShell)
		host.account("legacy", "legacy:x:1500:1500::/home/legacy:/bin/bash")
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
		})

		submitted := submitRolePreparation(t, f, token, hostID, "role-preparation-uid")
		response := apiResponse{Body: runRole(t, f, token, hostID, submitted, "namenode")}

		accounts := stepReportOf(t, response.Body, "accounts/namenode/"+clusterA+"-namenode-nn1")
		if accounts["outcome"] != "failed" || accounts["reason"] != roleprep.ReasonUIDConflict {
			t.Fatalf("the uid conflict was not refused: %v", accounts)
		}
		if commands := host.privilegedCommands(); len(commands) != 0 {
			t.Fatalf("the host executed %v despite the uid conflict", commands)
		}
	})
}

func TestAnExistingConfigurationDirectoryThatDiffersIsRefusedAndNeverRepaired(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		state string
	}{
		{name: "another owner and group", state: "odh-hdfs:odh-hdfs:755"},
		{name: "another mode", state: "root:root:700"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			storetest.Both(t, func(t *testing.T, db *store.DB) {
				emitted := deploymentEmitted(t)
				key := writePrincipalKey(t)
				host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
				host.path("/etc/hadoop/namenode/conf", tc.state)
				f := newRolePreparationFixture(t, db, host, emitted, key)

				token := operatorToken(t, f.fixture)
				hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
					{"role": "namenode", "instance": "nn1"},
				})

				submitted := submitRolePreparation(t, f, token, hostID, "role-preparation-owned")
				response := apiResponse{Body: runRole(t, f, token, hostID, submitted, "namenode")}

				paths := stepReportOf(t, response.Body, "paths/namenode/"+clusterA+"-namenode-nn1")
				if paths["outcome"] != "failed" || paths["reason"] != roleprep.ReasonPathConflict {
					t.Fatalf("the configuration directory that differs was not refused: %v", paths)
				}
				if paths["observed_state"] != "present" {
					t.Fatalf("the refused step reports %v, want the directory it found", paths["observed_state"])
				}
				for _, command := range host.privilegedCommands() {
					if strings.Contains(command, "/etc/hadoop/namenode/conf") {
						t.Fatalf("the host wrote onto a configuration directory it does not own: %q", command)
					}
				}
				if host.state("/etc/hadoop/namenode/conf") != tc.state {
					t.Fatalf("the configuration directory is now %q, want it left as %q", host.state("/etc/hadoop/namenode/conf"), tc.state)
				}
				if repairs := forbiddenRepairs(host.executed()); len(repairs) != 0 {
					t.Fatalf("the host ran a repair command: %v", repairs)
				}
			})
		})
	}
}

func TestAnEffectivePrivilegeGapStopsRolePreparationBeforeTheFirstChange(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		missing := entry.InstallPath + " -d -m 0750 -o odh-hdfs -g odh-hdfs /var/log/odh-hdfs"
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted, missing))
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
		})

		submitted := submitRolePreparation(t, f, token, hostID, "role-preparation-gap")
		response := apiResponse{Body: runRole(t, f, token, hostID, submitted, "namenode")}
		if response.Body["refused"] != roleprep.ReasonPrivilegesMissing {
			t.Fatalf("refused = %v, want %q", response.Body["refused"], roleprep.ReasonPrivilegesMissing)
		}
		reported := stringsOf(t, response.Body["missing_privileges"])
		if len(reported) != 1 || reported[0] != missing {
			t.Fatalf("missing privileges = %v, want the one line the host lacks", reported)
		}
		if commands := host.privilegedCommands(); len(commands) != 0 {
			t.Fatalf("the host executed %v before the gap was reported", commands)
		}
	})
}

func TestARoleHostWhoseListLosesAnEntryBetweenTwoStepsIsRefusedBeforeTheSecondStepRuns(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		lost := entry.InstallPath + " -d -m 0750 -o odh-zookeeper -g odh-zookeeper /var/log/odh-zookeeper"
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		reads := 0
		host.onListing = func() string {
			reads++
			if reads == 1 {
				return listingOf(emitted)
			}
			return listingOf(emitted, lost)
		}
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "zookeeper-voter", "instance": "zk1"},
		})

		submitted := submitRolePreparation(t, f, token, hostID, "role-preparation-loses-an-entry")
		report := runRole(t, f, token, hostID, submitted, "zookeeper-voter")

		if report["refused"] != roleprep.ReasonPrivilegesMissing {
			t.Fatalf("refused = %v, want %q (%v)", report["refused"], roleprep.ReasonPrivilegesMissing, report)
		}
		accounts := stepReportOf(t, report, "accounts/zookeeper-voter/"+clusterA+"-zookeeper-voter-zk1")
		if accounts["outcome"] != "observed" {
			t.Fatalf("the first step = %v, want the applied accounts step", accounts)
		}
		paths := stepReportOf(t, report, "paths/zookeeper-voter/"+clusterA+"-zookeeper-voter-zk1")
		if paths["outcome"] != "failed" || paths["refusal_kind"] != "policy_refused" {
			t.Fatalf("the second step = %v, want the refused paths step", paths)
		}
		reported := stringsOf(t, paths["missing_privileges"])
		if len(reported) != 1 || reported[0] != lost {
			t.Fatalf("missing privileges = %v, want the entry the host lost", reported)
		}
		for _, command := range host.privilegedCommands() {
			if strings.Contains(command, "/var/log/odh-zookeeper") {
				t.Fatalf("the host executed %q although the listing no longer covers it", command)
			}
		}
	})
}

func TestAFailureThatMerelyResemblesADenialIsACommandFailure(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		host.failOn(entry.GroupaddPath, "groupadd: the group is not allowed to be created by this service\n")
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
		})

		submitted := submitRolePreparation(t, f, token, hostID, "role-preparation-resembles-a-denial")
		report := runRole(t, f, token, hostID, submitted, "namenode")

		accounts := stepReportOf(t, report, "accounts/namenode/"+clusterA+"-namenode-nn1")
		if accounts["refusal_kind"] != "command_failed" || accounts["reason"] != roleprep.ReasonCommandFailed {
			t.Fatalf("a failure sudo did not write was recorded as %v: %v", accounts["refusal_kind"], accounts)
		}
	})
}

func TestAManagerPolicyRefusalNamesTheOperationTheCommandAndTheMissingList(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		host.failOn(entry.GroupaddPath, "sudo: a password is required\n")
		host.refuseOn(entry.GroupaddPath)
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
		})

		submitted := submitRolePreparation(t, f, token, hostID, "role-preparation-sudo-denial")
		report := runRole(t, f, token, hostID, submitted, "namenode")

		accounts := stepReportOf(t, report, "accounts/namenode/"+clusterA+"-namenode-nn1")
		if accounts["refusal_kind"] != "policy_refused" {
			t.Fatalf("a denial sudo wrote was recorded as %v: %v", accounts["refusal_kind"], accounts)
		}

		var operation, command, missingList string
		query := "SELECT refusal_operation, refusal_command, refusal_missing_list FROM attempt WHERE refusal_kind = 'policy_refused'"
		if err := db.SQL().QueryRowContext(context.Background(), db.Rebind(query)).Scan(&operation, &command, &missingList); err != nil {
			t.Fatalf("read the recorded refusal: %v", err)
		}
		if operation != "accounts/namenode/"+clusterA+"-namenode-nn1" {
			t.Fatalf("refusal operation = %q, want the step that was refused", operation)
		}
		if command != entry.GroupaddPath+" --system odh-hdfs" {
			t.Fatalf("refusal command = %q, want the literal command line", command)
		}
		if missingList != "odh-manager" {
			t.Fatalf("refusal missing list = %q, want the list the entry belongs to", missingList)
		}
	})
}

func TestRolePreparationMutatesNothingWithoutAnApprovedRecord(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
		})

		absent := runRolePreparation(t, f, token, hostID, "op-absent")
		requireRefusal(t, absent, http.StatusNotFound, api.CodeNotFound)

		if commands := host.executed(); len(commands) != 0 {
			t.Fatalf("executed commands = %v, want none", commands)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none", n)
		}
	})
}

func TestACallerCannotShapeThePlanOfARolePreparationOperation(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
		})

		plan := map[string]any{
			"steps": []any{
				map[string]any{
					"name": "accounts/namenode/" + clusterA + "-namenode-nn1",
					"targets": []any{map[string]any{
						"ref":           "namenode/localhost/" + clusterA + "-namenode-nn1",
						"desired_state": "present",
						"probe":         "account_present",
						"effect_class":  "non_retryable",
					}},
				},
			},
		}
		submitted := submit(t, f.fixture, token, "/api/v1/clusters/"+clusterA+"/operations", map[string]any{
			"idempotency_key": "shaped-role-preparation",
			"kind":            roleprep.Kind,
			"plan":            plan,
		})
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit the shaped operation = %d (%s)", submitted.Status, submitted.Raw)
		}

		response := runRolePreparation(t, f, token, hostID, field(t, submitted, "operation_id"))
		requireRefusal(t, response, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, response)
		if params["reason"] != roleprep.ReasonOperationHost {
			t.Fatalf("reason = %v, want %q", params["reason"], roleprep.ReasonOperationHost)
		}
		if commands := host.executed(); len(commands) != 0 {
			t.Fatalf("executed commands = %v, want none", commands)
		}
	})
}

func TestRoleDataPathsAreProposedFromTheMountsPresentAndConfirmedByTheOperator(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		host.mount(fakeMount{target: "/data", source: "/dev/sdb1", fstype: "xfs", availableKB: 40960000})
		host.directory("/data/odh/" + clusterA + "-namenode-nn1")
		host.directory("/odh/" + clusterA + "-namenode-nn1")
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
		})

		proposals := read(t, f.fixture, token, roleDataPathsPath(clusterA, hostID)+"/proposals")
		if proposals.Status != http.StatusOK {
			t.Fatalf("read the proposals = %d (%s)", proposals.Status, proposals.Raw)
		}
		list, _ := proposals.Body["proposals"].([]any)
		if len(list) != 1 {
			t.Fatalf("proposals = %s, want one per placed role instance", proposals.Raw)
		}
		proposal := object(t, list[0])
		candidates, _ := proposal["candidates"].([]any)
		if len(candidates) != 2 {
			t.Fatalf("candidates = %v, want one per mount the host has", candidates)
		}
		first := object(t, candidates[0])
		if first["mount_point"] != "/" || first["system_disk"] != true || first["risk"] == "" {
			t.Fatalf("the system disk candidate carries no risk: %v", first)
		}
		second := object(t, candidates[1])
		if second["mount_point"] != "/data" || second["system_disk"] != false || second["risk"] != "" {
			t.Fatalf("the data volume candidate is wrong: %v", second)
		}
		if second["path"] != "/data/odh/"+clusterA+"-namenode-nn1" {
			t.Fatalf("candidate path = %v", second["path"])
		}

		refused := putRoleDataPath(t, f, token, hostID, map[string]any{
			"role":     "namenode",
			"instance": "nn1",
			"path":     "/odh/" + clusterA + "-namenode-nn1",
		})
		requireRefusal(t, refused, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, refused)
		if params["reason"] != roleprep.ReasonSystemDisk || params["risk"] == "" {
			t.Fatalf("the system disk refusal carries no risk: %v", params)
		}

		absent := putRoleDataPath(t, f, token, hostID, map[string]any{
			"role":     "namenode",
			"instance": "nn1",
			"path":     "/data/odh/absent",
		})
		requireRefusal(t, absent, http.StatusConflict, api.CodeConflict)
		_, params = refusal(t, absent)
		if params["reason"] != roleprep.ReasonDataPathAbsent {
			t.Fatalf("reason = %v, want %q", params["reason"], roleprep.ReasonDataPathAbsent)
		}

		confirmed := putRoleDataPath(t, f, token, hostID, map[string]any{
			"role":     "namenode",
			"instance": "nn1",
			"path":     "/data/odh/" + clusterA + "-namenode-nn1",
		})
		if confirmed.Status != http.StatusOK {
			t.Fatalf("confirm the data path = %d (%s)", confirmed.Status, confirmed.Raw)
		}
		if confirmed.Body["mount_point"] != "/data" || confirmed.Body["system_disk"] != false {
			t.Fatalf("confirmed data path = %s", confirmed.Raw)
		}

		listed := read(t, f.fixture, token, roleDataPathsPath(clusterA, hostID))
		if listed.Status != http.StatusOK {
			t.Fatalf("read the confirmed data paths = %d (%s)", listed.Status, listed.Raw)
		}
		paths, _ := listed.Body["paths"].([]any)
		if len(paths) != 1 || object(t, paths[0])["path"] != "/data/odh/"+clusterA+"-namenode-nn1" {
			t.Fatalf("confirmed paths = %s", listed.Raw)
		}

		row := requireLastAudit(t, auditChain(t, db), "role_data_path_confirm")
		if row.Detail["mount_point"] != "/data" || row.Detail["system_disk"] != false {
			t.Fatalf("audit detail = %s", detailText(t, row))
		}
	})
}

func TestASystemDiskDataPathIsAdmittedOnlyExplicitlyAndCarriesItsRisk(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		host.directory("/odh/" + clusterA + "-namenode-nn1")
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
		})

		confirmed := putRoleDataPath(t, f, token, hostID, map[string]any{
			"role":              "namenode",
			"instance":          "nn1",
			"path":              "/odh/" + clusterA + "-namenode-nn1",
			"admit_system_disk": true,
		})
		if confirmed.Status != http.StatusOK {
			t.Fatalf("confirm the system disk data path = %d (%s)", confirmed.Status, confirmed.Raw)
		}
		if confirmed.Body["system_disk"] != true || confirmed.Body["risk"] == "" {
			t.Fatalf("the admitted system disk path carries no risk: %s", confirmed.Raw)
		}
	})
}

func TestAMountThatDisappearsRefusesOnlyTheDependentRole(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		host.mount(fakeMount{target: "/data", source: "/dev/sdb1", fstype: "xfs", availableKB: 40960000})
		host.directory("/data/odh/" + clusterA + "-namenode-nn1")
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
			{"role": "zookeeper-voter", "instance": "zk1"},
		})

		confirmed := putRoleDataPath(t, f, token, hostID, map[string]any{
			"role":     "namenode",
			"instance": "nn1",
			"path":     "/data/odh/" + clusterA + "-namenode-nn1",
		})
		if confirmed.Status != http.StatusOK {
			t.Fatalf("confirm the data path = %d (%s)", confirmed.Status, confirmed.Raw)
		}

		host.unmount("/data")

		submitted := submitRolePreparation(t, f, token, hostID, "role-preparation-mount")
		response := apiResponse{Body: runRole(t, f, token, hostID, submitted, "namenode")}

		accounts := stepReportOf(t, response.Body, "accounts/namenode/"+clusterA+"-namenode-nn1")
		if accounts["outcome"] != "failed" || accounts["reason"] != roleprep.ReasonMountAbsent {
			t.Fatalf("the dependent role was not refused: %v", accounts)
		}
		other := runRole(t, f, token, hostID, submitted, "zookeeper-voter")
		zookeeper := stepReportOf(t, other, "paths/zookeeper-voter/"+clusterA+"-zookeeper-voter-zk1")
		if zookeeper["outcome"] != "observed" {
			t.Fatalf("the unrelated role did not stay available: %v", zookeeper)
		}
		for _, command := range host.privilegedCommands() {
			if strings.Contains(command, "odh-hdfs") {
				t.Fatalf("the host prepared a role whose data volume is gone: %q", command)
			}
		}
	})
}

func TestEveryDeclaredDirectoryStaysOutsideThePayloadRootAndNoDaemonWritablePathLiesInsideIt(t *testing.T) {
	t.Parallel()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	if err := manifest.Separation(); err != nil {
		t.Fatalf("the declared roots are not separate: %v", err)
	}

	declared := append(manifest.ConfigurationDirectories(), manifest.LogDirectories()...)
	for _, path := range declared {
		if strings.ContainsAny(path, "{}*?[]") {
			t.Fatalf("the declared directory %s is not literal", path)
		}
		if strings.HasPrefix(path, manifest.Roots.Payload+"/") || path == manifest.Roots.Payload {
			t.Fatalf("the declared directory %s lies inside the payload root", path)
		}
	}

	emitted := deploymentEmitted(t)
	for _, list := range emitted.Lists {
		for _, item := range list.Entries {
			if item.Command.Command != entry.InstallPath {
				continue
			}
			arguments := item.Command.Arguments
			destination := arguments[len(arguments)-1]
			owner := ""
			for index, argument := range arguments {
				if argument == "-o" && index+1 < len(arguments) {
					owner = arguments[index+1]
				}
			}
			if owner == "" || owner == "root" {
				continue
			}
			if strings.HasPrefix(destination, manifest.Roots.Payload+"/") || destination == manifest.Roots.Payload {
				t.Fatalf("the daemon-writable entry %q lies inside the payload root", item.Text())
			}
		}
	}
}

func TestTheCommandLineSubmitsRunsAndConfirmsRolePreparation(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		host.mount(fakeMount{target: "/data", source: "/dev/sdb1", fstype: "xfs", availableKB: 40960000})
		host.directory("/data/odh/" + clusterA + "-namenode-nn1")
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
		})

		out := &strings.Builder{}
		errOut := &strings.Builder{}
		if err := cliExecute(t, []string{
			"createHostRolePreparation",
			"--cluster", clusterA,
			"--host", hostID,
			"--body", `{"idempotency_key":"role-preparation-cli"}`,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, out, errOut); err != nil {
			t.Fatalf("createHostRolePreparation: %v (%s)", err, errOut.String())
		}
		operationID := firstOperationID(t, out.String())
		if operationID == "" {
			t.Fatalf("createHostRolePreparation output = %s", out.String())
		}

		proposalsOut := &strings.Builder{}
		proposalsErr := &strings.Builder{}
		if err := cliExecute(t, []string{
			"listHostRoleDataPathProposals",
			"--cluster", clusterA,
			"--host", hostID,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, proposalsOut, proposalsErr); err != nil {
			t.Fatalf("listHostRoleDataPathProposals: %v (%s)", err, proposalsErr.String())
		}
		if !strings.Contains(proposalsOut.String(), "/data/odh/"+clusterA+"-namenode-nn1") {
			t.Fatalf("proposals output = %s", proposalsOut.String())
		}

		confirmOut := &strings.Builder{}
		confirmErr := &strings.Builder{}
		if err := cliExecute(t, []string{
			"confirmHostRoleDataPath",
			"--cluster", clusterA,
			"--host", hostID,
			"--body", `{"role":"namenode","instance":"nn1","path":"/data/odh/` + clusterA + `-namenode-nn1"}`,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, confirmOut, confirmErr); err != nil {
			t.Fatalf("confirmHostRoleDataPath: %v (%s)", err, confirmErr.String())
		}
		if !strings.Contains(confirmOut.String(), `"mount_point":"/data"`) {
			t.Fatalf("confirm output = %s", confirmOut.String())
		}

		runOut := &strings.Builder{}
		runErr := &strings.Builder{}
		if err := cliExecute(t, []string{
			"runHostRolePreparation",
			"--cluster", clusterA,
			"--host", hostID,
			"--body", `{"operation_id":"` + operationID + `"}`,
			"--server", f.server.URL,
			"--token", token,
			"--json",
		}, runOut, runErr); err != nil {
			t.Fatalf("runHostRolePreparation: %v (%s)", err, runErr.String())
		}
		if !strings.Contains(runOut.String(), `"state":"completed"`) {
			t.Fatalf("runHostRolePreparation output = %s", runOut.String())
		}
	})
}

func firstOperationID(t *testing.T, document string) string {
	t.Helper()

	var decoded struct {
		Operations []struct {
			ID string `json:"operation_id"`
		} `json:"operations"`
	}
	if err := json.Unmarshal([]byte(document), &decoded); err != nil {
		t.Fatalf("output %q is not JSON: %v", document, err)
	}
	if len(decoded.Operations) == 0 {
		return ""
	}
	return decoded.Operations[0].ID
}

func TestAnUndeclaredRoleIsRefusedBeforeAnyRecordExists(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "namenode", "instance": "nn1"},
		})
		execute(t, db, store.Bind(db.Engine(), "INSERT INTO host_intended_role (host_id, role, instance) VALUES (?, ?, ?)"), hostID, "spark-driver", "sd1")

		response := submit(t, f.fixture, token, rolePreparationPath(clusterA, hostID), map[string]any{"idempotency_key": "role-preparation-undeclared"})
		requireRefusal(t, response, http.StatusConflict, api.CodeConflict)
		_, params := refusal(t, response)
		if params["reason"] != roleprep.ReasonRoleNotDeclared {
			t.Fatalf("reason = %v, want %q", params["reason"], roleprep.ReasonRoleNotDeclared)
		}
		if n := count(t, db, "SELECT count(*) FROM operation"); n != 0 {
			t.Fatalf("operations = %d, want none", n)
		}
		if commands := host.executed(); len(commands) != 0 {
			t.Fatalf("executed commands = %v, want none", commands)
		}
	})
}

func TestAManagementRoleIsNotPreparedByRolePreparation(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		emitted := deploymentEmitted(t)
		key := writePrincipalKey(t)
		host := newRoleHost(t, principalPublicKey(t, key), listingOf(emitted))
		f := newRolePreparationFixture(t, db, host, emitted, key)

		token := operatorToken(t, f.fixture)
		hostID := seedRoleHost(t, f, token, "localhost", host.fingerprint, []map[string]any{
			{"role": "manager", "instance": ""},
			{"role": "namenode", "instance": "nn1"},
		})

		submitted := submitRolePreparation(t, f, token, hostID, "role-preparation-management")
		if len(submitted) != 1 {
			t.Fatalf("submitted operations = %v, want only the role instance", submitted)
		}
		report := runRole(t, f, token, hostID, submitted, "namenode")
		if len(stepsOf(t, report)) != 3 {
			t.Fatalf("steps = %v, want only the role instance steps", report["steps"])
		}
		for _, command := range host.privilegedCommands() {
			if strings.Contains(command, "odh-manager") {
				t.Fatalf("role preparation touched the manager: %q", command)
			}
		}
	})
}
