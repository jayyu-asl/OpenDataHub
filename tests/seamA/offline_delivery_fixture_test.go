package seama_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/agenttarget"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	deliveryHostName = "localhost"
	deliveryAgentID  = "agent-localhost"
)

type hostUnit struct {
	active    string
	mainPID   string
	execStart string
}

type deliveryHost struct {
	address     string
	fingerprint string
	listener    net.Listener

	mu          sync.Mutex
	connections int
	commands    []string
	files       map[string][]byte
	payloads    map[string]bool
	installed   map[string]bool
	paths       map[string]string
	units       map[string]hostUnit
	digests     map[string]string
	refuse      map[string]string
}

func newDeliveryHost(t *testing.T) *deliveryHost {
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

	host := &deliveryHost{
		address:     listener.Addr().String(),
		fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
		listener:    listener,
		files:       map[string][]byte{},
		payloads:    map[string]bool{},
		installed:   map[string]bool{},
		paths:       map[string]string{},
		units:       map[string]hostUnit{},
		digests:     map[string]string{},
		refuse:      map[string]string{},
	}
	go host.watch()
	return host
}

func (h *deliveryHost) watch() {
	for {
		connection, err := h.listener.Accept()
		if err != nil {
			return
		}
		h.mu.Lock()
		h.connections++
		h.mu.Unlock()
		_ = connection.Close()
	}
}

func (h *deliveryHost) sshConnections() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.connections
}

func (h *deliveryHost) run(_ context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
	stdout, stderr, status := h.answer(append([]string{path}, arguments...))
	if status != 0 {
		return stdout, stderr, agentclient.Exit{Status: int32(status)}
	}
	return stdout, stderr, nil
}

func (h *deliveryHost) answer(argv []string) (string, string, int) {
	h.mu.Lock()
	defer h.mu.Unlock()

	command := strings.Join(argv, " ")
	h.commands = append(h.commands, command)
	if message, refused := h.refuse[command]; refused {
		return "", message, 1
	}
	if len(argv) == 0 {
		return "", "bash: no command\n", 127
	}

	switch {
	case argv[0] == "/usr/bin/cat" && len(argv) == 2:
		if content, present := h.files[argv[1]]; present {
			return string(content), "", 0
		}
		return "", "cat: " + argv[1] + ": No such file or directory\n", 1
	case argv[0] == "/usr/bin/find" && len(argv) == 4 && argv[2] == "-type" && argv[3] == "f":
		if !h.payloads[argv[1]] {
			return "", "find: '" + argv[1] + "': No such file or directory\n", 1
		}
		prefix := argv[1] + "/"
		found := make([]string, 0, len(h.files))
		for path := range h.files {
			if strings.HasPrefix(path, prefix) {
				found = append(found, path)
			}
		}
		sort.Strings(found)
		return strings.Join(found, "\n") + "\n", "", 0
	case argv[0] == "/usr/bin/rpm" && len(argv) == 3 && argv[1] == "--query":
		if h.installed[argv[2]] {
			return argv[2] + "-1.0.0-1.x86_64\n", "", 0
		}
		return "", "package " + argv[2] + " is not installed\n", 1
	case argv[0] == "/usr/bin/stat" && len(argv) == 4:
		if state, present := h.paths[argv[3]]; present {
			return state + "\n", "", 0
		}
		return "", "stat: cannot statx: No such file or directory\n", 1
	case argv[0] == "/usr/bin/sha256sum" && len(argv) == 2:
		digest, present := h.digests[argv[1]]
		if !present {
			content, carried := h.files[argv[1]]
			if !carried {
				return "", "sha256sum: " + argv[1] + ": No such file or directory\n", 1
			}
			sum := sha256.Sum256(content)
			digest = hex.EncodeToString(sum[:])
		}
		return digest + "  " + argv[1] + "\n", "", 0
	case argv[0] == "/usr/bin/systemctl" && len(argv) >= 3 && argv[1] == "show":
		unit, declared := h.units[argv[2]]
		if !declared {
			return "ActiveState=inactive\nMainPID=0\nExecStart=\n", "", 0
		}
		execStart := ""
		if unit.execStart != "" {
			execStart = "{ path=" + unit.execStart + " ; argv[]=" + unit.execStart + " ; ignore_errors=no ; pid=" + unit.mainPID + " ; status=0 }"
		}
		return "ActiveState=" + unit.active + "\nMainPID=" + unit.mainPID + "\nExecStart=" + execStart + "\n", "", 0
	case argv[0] == entry.SudoPath && len(argv) > 1 && argv[1] == entry.NonInteractive:
		return h.privileged(argv[2:])
	}
	return "", "bash: " + argv[0] + ": command not found\n", 127
}

func (h *deliveryHost) privileged(argv []string) (string, string, int) {
	if len(argv) == 0 {
		return "", "sudo: no command\n", 1
	}
	switch argv[0] {
	case entry.DnfPath:
		for index, argument := range argv {
			if argument == "install" {
				for _, name := range argv[index+1:] {
					h.installed[name] = true
				}
				break
			}
		}
		return "", "", 0
	case entry.InstallPath:
		return h.install(argv)
	case entry.SystemctlPath:
		if len(argv) == 2 && argv[1] == "daemon-reload" {
			return "", "", 0
		}
	}
	return "", "sudo: " + argv[0] + ": command not found\n", 1
}

func (h *deliveryHost) install(argv []string) (string, string, int) {
	if len(argv) < 5 || argv[1] != "-m" {
		return "", "install: invalid argument\n", 1
	}
	destination := argv[len(argv)-1]
	for _, source := range argv[3 : len(argv)-1] {
		content, present := h.files[source]
		if !present {
			return "", "install: cannot stat '" + source + "': No such file or directory\n", 1
		}
		h.files[strings.TrimSuffix(destination, "/")+"/"+filepath.Base(source)] = content
	}
	return "", "", 0
}

func (h *deliveryHost) placedFiles() map[string]string {
	h.mu.Lock()
	defer h.mu.Unlock()

	placed := make(map[string]string, len(h.files))
	for path, content := range h.files {
		placed[path] = string(content)
	}
	return placed
}

func (h *deliveryHost) installedPackages() map[string]string {
	h.mu.Lock()
	defer h.mu.Unlock()

	packages := make(map[string]string, len(h.installed))
	for name, installed := range h.installed {
		packages[name] = strconv.FormatBool(installed)
	}
	return packages
}

func (h *deliveryHost) executed() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.commands...)
}

func (h *deliveryHost) privilegedCommands() []string {
	found := make([]string, 0, 8)
	for _, command := range h.executed() {
		if strings.HasPrefix(command, entry.SudoPath+" "+entry.NonInteractive+" ") {
			found = append(found, command)
		}
	}
	return found
}

func (h *deliveryHost) placeDocument(path string, content []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.files[path] = content
}

func (h *deliveryHost) placedAt(path string) ([]byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	content, present := h.files[path]
	return content, present
}

func (h *deliveryHost) placePayloadTree(t *testing.T, mediaRoot, payloadRoot string) {
	t.Helper()

	h.mu.Lock()
	defer h.mu.Unlock()

	root := strings.TrimSuffix(payloadRoot, "/")
	err := filepath.Walk(mediaRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		relative, err := filepath.Rel(mediaRoot, path)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		slashed := filepath.ToSlash(relative)
		h.files[root+"/"+slashed] = content
		h.payloads[root+"/"+strings.Split(slashed, "/")[0]] = true
		return nil
	})
	if err != nil {
		t.Fatalf("place the payload tree: %v", err)
	}
}

func (h *deliveryHost) stagePath(path, state string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.paths[path] = state
}

func (h *deliveryHost) unstagePath(path string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.paths, path)
}

func (h *deliveryHost) runUnit(unit, active, mainPID, execStart string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.units[unit] = hostUnit{active: active, mainPID: mainPID, execStart: execStart}
}

func (h *deliveryHost) digestOfPath(path, digest string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.digests[path] = strings.TrimPrefix(digest, "sha256:")
}

func (h *deliveryHost) refuseCommand(command, message string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refuse[command] = message
}

type agentStand struct {
	attempts *attempt.Manager
	agentID  string
	hostName string
	cancel   context.CancelFunc
	done     chan struct{}

	mu     sync.Mutex
	failed error
}

type hostRunner func(ctx context.Context, stdin []byte, path string, arguments ...string) (string, string, error)

func serveAgent(t *testing.T, attempts *attempt.Manager, admission privilege.Admission, runner hostRunner, agentID, hostName string) *agentStand {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	stand := &agentStand{
		attempts: attempts,
		agentID:  agentID,
		hostName: hostName,
		cancel:   cancel,
		done:     make(chan struct{}),
	}
	executor := agentclient.Executor{Admission: admission, Run: func(ctx context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
		return runner(ctx, stdin, path, arguments...)
	}}
	go stand.serve(ctx, executor)
	t.Cleanup(func() {
		stand.stop()
		if err := stand.failure(); err != nil {
			t.Errorf("the agent standing in for the host stopped: %v", err)
		}
	})
	return stand
}

func (a *agentStand) serve(ctx context.Context, executor agentclient.Executor) {
	defer close(a.done)

	idle := time.Millisecond
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		claimed, err := a.attempts.Claim(ctx, attempt.ClaimInput{AgentID: a.agentID, Host: a.hostName})
		if err != nil {
			if ctx.Err() == nil {
				a.fail(err)
			}
			return
		}
		if !claimed.HasWork {
			time.Sleep(idle)
			if idle < 32*time.Millisecond {
				idle *= 2
			}
			continue
		}
		idle = time.Millisecond
		acknowledged, err := a.attempts.Ack(ctx, a.agentID, claimed.AttemptID, claimed.Fence)
		if err != nil {
			if ctx.Err() == nil {
				a.fail(err)
			}
			return
		}
		if !acknowledged.Accepted {
			continue
		}
		worked := executor.Execute(ctx, &agentv1.Effect{
			Kind:   claimed.Effect.Kind,
			Unit:   claimed.Effect.Unit,
			Target: claimed.Effect.Target,
			Argv:   claimed.Effect.Argv,
			Stdin:  claimed.Effect.Stdin,
		}, claimed.Probe)
		outcome := effect.OutcomeObserved
		if worked.RefusalKind != "" {
			outcome = effect.OutcomeFailed
		}
		recorded, err := a.attempts.Result(ctx, attempt.ResultInput{
			AgentID:           a.agentID,
			AttemptID:         claimed.AttemptID,
			Fence:             claimed.Fence,
			Outcome:           outcome,
			RefusalKind:       worked.RefusalKind,
			Probe:             worked.Probe,
			ObservedState:     worked.ObservedState,
			MissingPrivileges: worked.MissingPrivileges,
			Operation:         worked.Operation,
			Command:           worked.Command,
			MissingList:       worked.MissingList,
			ExitStatus:        worked.ExitStatus,
			Stdout:            worked.Stdout,
			Stderr:            worked.Stderr,
			StdoutTruncated:   worked.StdoutTruncated,
			StderrTruncated:   worked.StderrTruncated,
			Source:            attempt.SourceAgent,
		})
		if err != nil {
			if ctx.Err() == nil {
				a.fail(err)
			}
			return
		}
		if !recorded.Accepted {
			a.fail(fmt.Errorf("the manager refused the agent's result: %s", recorded.Reason))
			return
		}
	}
}

func (a *agentStand) fail(err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.failed == nil {
		a.failed = err
	}
}

func (a *agentStand) failure() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.failed
}

func (a *agentStand) stop() {
	a.cancel()
	<-a.done
}

type deliveryFixture struct {
	*fixture
	host      *deliveryHost
	mediaRoot string
	agent     *agentStand
}

func completeBundles(manifest rolemanifest.Manifest, given map[string]map[string]string) map[string]map[string]string {
	bundles := make(map[string]map[string]string, len(manifest.Artifacts))
	for _, artifact := range manifest.Artifacts {
		if artifact.Kind != distribution.KindComponentBundle {
			continue
		}
		files, declared := given[artifact.ID]
		if !declared {
			files = map[string]string{"bin/" + artifact.ID: "#!/bin/sh\n"}
		}
		bundles[artifact.ID] = files
	}
	return bundles
}

func signedTestDistribution(t *testing.T, mediaRoot string, bundles map[string]map[string]string, documents []distribution.Document) (distribution.Verification, distribution.Manifest) {
	t.Helper()

	identifiers := make([]string, 0, len(bundles))
	for id := range bundles {
		identifiers = append(identifiers, id)
	}
	sort.Strings(identifiers)

	artifacts := make([]distribution.Artifact, 0, len(identifiers))
	for _, id := range identifiers {
		entries := make([]distribution.Entry, 0, len(bundles[id]))
		paths := make([]string, 0, len(bundles[id]))
		for path := range bundles[id] {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			entries = append(entries, distribution.Entry{Path: path, Content: []byte(bundles[id][path])})
		}
		identity, err := distribution.ContentDigest(entries)
		if err != nil {
			t.Fatalf("digest the payload of %s: %v", id, err)
		}
		artifacts = append(artifacts, distribution.Artifact{
			ID:             id,
			Kind:           distribution.KindComponentBundle,
			Version:        "1.0.0",
			PlannedVersion: "1.0.0",
			Identity:       identity,
			Manifest:       "bundle-manifest.json",
			Notices:        []string{"NOTICE"},
			Sources:        []string{id + "-source"},
			Evidence: []distribution.Evidence{{
				ID:     id + "-inventory",
				Kind:   distribution.EvidenceInventory,
				Tool:   "syft",
				Scope:  distribution.ScopeIntegrityAid,
				Digest: "sha256:" + strings.Repeat("0", 64),
			}},
		})
	}

	document := distribution.Manifest{
		SchemaVersion:   distribution.SchemaVersion,
		Distribution:    distribution.Release{ID: "odh-test", Version: "0.0.1"},
		MediaRevision:   "test-r1",
		PayloadRoot:     "/opt/odh/bundles",
		AdmittedCells:   []distribution.Cell{{OSID: "rhel", OSMajor: 9, Arch: "x86_64"}},
		Artifacts:       artifacts,
		Definitions:     []definition.Pin{{ID: "zookeeper", Major: 1, Adapter: definition.Adapter{ID: "zookeeper", Major: 1}, Document: "sha256:" + strings.Repeat("0", 64)}},
		PlacedDocuments: documents,
	}
	source, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the test distribution: %v", err)
	}
	schema, err := os.ReadFile(distributionSchemaPath)
	if err != nil {
		t.Fatalf("read the published distribution schema: %v", err)
	}
	pinned, err := distribution.Parse(source, schema)
	if err != nil {
		t.Fatalf("parse the test distribution: %v", err)
	}

	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("draw the release key: %v", err)
	}
	trust, err := distribution.NewTrust(distribution.Key{ID: "test-release", PublicKey: public})
	if err != nil {
		t.Fatalf("admit the release key: %v", err)
	}

	for _, id := range identifiers {
		reference, err := pinned.Resolve(id)
		if err != nil {
			t.Fatalf("resolve %s: %v", id, err)
		}
		for path, content := range bundles[id] {
			target := filepath.Join(mediaRoot, reference.Directory, filepath.FromSlash(path))
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatalf("create the media directory: %v", err)
			}
			if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
				t.Fatalf("write the media entry %s: %v", path, err)
			}
		}
	}

	return distribution.Verification{
		Distribution: "odh-test",
		Source:       source,
		SchemaSource: schema,
		Signature:    distribution.Signature{KeyID: "test-release", Bytes: ed25519.Sign(private, source)},
		Trust:        trust,
	}, pinned
}

func newDeliveryFixture(t *testing.T, db *store.DB, host *deliveryHost, manifest rolemanifest.Manifest, roleSource, schemaSource []byte, admission privilege.Admission, verification distribution.Verification, mediaRoot string) *deliveryFixture {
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
	commands, err := agentcommand.New(agentcommand.Options{
		Operations: operations,
		Attempts:   attempts,
		Interval:   5 * time.Millisecond,
		Timeout:    60 * time.Second,
	})
	if err != nil {
		t.Fatalf("build the command service: %v", err)
	}

	deliveryService, err := delivery.New(delivery.Options{
		DB:                 db,
		Epoch:              holdingEpoch{},
		Inventory:          inventoryService,
		Attempts:           attempts,
		Operations:         operations,
		Manifest:           manifest,
		Verification:       verification,
		MediaRoot:          mediaRoot,
		RoleManifest:       roleSource,
		RoleManifestSchema: schemaSource,
		Target: func(host inventory.Host, label string, principal api.Principal, correlationID string) adapter.Target {
			return agenttarget.New(agenttarget.Options{
				Commands:      commands,
				Scope:         host.Cluster,
				Hostname:      host.DNSName,
				Operation:     label,
				Actor:         principal.Identity,
				Effective:     principal.Effective,
				CorrelationID: correlationID,
			})
		},
	})
	if err != nil {
		t.Fatalf("build the delivery service: %v", err)
	}

	registry := app.Registry(app.Dependencies{
		Store:     db,
		Auth:      service,
		Inventory: inventoryService,
		Operation: operations,
		Delivery:  deliveryService,
	})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &deliveryFixture{
		fixture:   &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts},
		host:      host,
		mediaRoot: mediaRoot,
		agent:     serveAgent(t, attempts, admission, host.run, deliveryAgentID, deliveryHostName),
	}
}

func deliveryInstallPath(cluster, hostID string) string {
	return hostsPath(cluster) + "/" + hostID + "/delivery/install"
}

func deliveryExecutionPath(cluster, hostID string) string {
	return deliveryInstallPath(cluster, hostID) + "/execution"
}

func deliveryBundlesPath(cluster, hostID string) string {
	return hostsPath(cluster) + "/" + hostID + "/bundles"
}

func deliveryTransitionPath(cluster, hostID, bundle string) string {
	return deliveryBundlesPath(cluster, hostID) + "/" + bundle + "/transitions"
}

func deliveryRecoveryPath(cluster, hostID, bundle string) string {
	return deliveryBundlesPath(cluster, hostID) + "/" + bundle + "/recovery"
}

func seedDeliveryHost(t *testing.T, f *deliveryFixture, token, dnsName, fingerprint string, roles ...map[string]any) string {
	t.Helper()

	cluster := submit(t, f.fixture, token, clustersPath, map[string]any{"name": clusterA})
	if cluster.Status != http.StatusCreated {
		t.Fatalf("create cluster = %d (%s)", cluster.Status, cluster.Raw)
	}
	body := map[string]any{
		"dns_name":                 dnsName,
		"ssh_host_key_fingerprint": fingerprint,
	}
	if len(roles) > 0 {
		body["intended_roles"] = roles
	}
	host := submit(t, f.fixture, token, hostsPath(clusterA), body)
	if host.Status != http.StatusCreated {
		t.Fatalf("create host = %d (%s)", host.Status, host.Raw)
	}
	return field(t, host, "host_id")
}

func roleReference(role, instance string) map[string]any {
	return map[string]any{"role": role, "instance": instance}
}

func transition(t *testing.T, f *deliveryFixture, token, hostID, bundle string, state delivery.State, extra map[string]any) apiResponse {
	t.Helper()

	body := map[string]any{"state": state}
	for name, value := range extra {
		body[name] = value
	}
	return submit(t, f.fixture, token, deliveryTransitionPath(clusterA, hostID, bundle), body)
}

func bundleStates(t *testing.T, response apiResponse, bundle string) map[string]any {
	t.Helper()

	list, ok := response.Body["bundles"].([]any)
	if !ok {
		t.Fatalf("bundles = %v, want a list (%s)", response.Body["bundles"], response.Raw)
	}
	for _, item := range list {
		record := object(t, item)
		if record["bundle_id"] == bundle {
			return record
		}
	}
	t.Fatalf("the report carries no bundle %q: %s", bundle, response.Raw)
	return nil
}

func statesOf(t *testing.T, bundle map[string]any) []delivery.State {
	t.Helper()

	list, ok := bundle["states"].([]any)
	if !ok {
		t.Fatalf("states = %v, want a list", bundle["states"])
	}
	states := make([]delivery.State, 0, len(list))
	for _, item := range list {
		record := object(t, item)
		name, _ := record["state"].(string)
		state, err := delivery.ParseState(name)
		if err != nil {
			t.Fatalf("the report carries the state %q: %v", name, err)
		}
		states = append(states, state)
	}
	return states
}
