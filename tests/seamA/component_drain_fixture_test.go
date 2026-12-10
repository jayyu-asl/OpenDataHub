package seama_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/zookeeper"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/component"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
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
	drainService     = zookeeper.ID
	drainRole        = zookeeper.Role
	drainInstance    = "zk2"
	drainHostName    = "zk2.example.test"
	drainFingerprint = "SHA256:3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f8091a2b"
	drainAgentID     = "agent-drain-zk2"
	drainConfigPath  = "/etc/zookeeper/zookeeper-voter/conf/zoo.cfg"
	drainMyIDPath    = "/var/lib/odh-zookeeper/zk2/myid"
	drainPort        = "2181"
	drainSelf        = "127.0.0.2"
	drainFollower    = "127.0.0.1"
	drainLeader      = "127.0.0.3"
	drainStopStdout  = "ZooKeeper JMX enabled by default\nStopping zookeeper ... STOPPED\n"
	drainStopStderr  = "WARN the ensemble recorded the withdrawal of the follower vote\n"
	drainProbeAnswer = "Zookeeper version: 3.10.0\nMode: follower\n"
	drainConfig      = "tickTime=2000\ninitLimit=10\nsyncLimit=5\nadmin.enableServer=false\ndataDir=/var/lib/odh-zookeeper/zk2\nclientPort=2181\nclientPortAddress=127.0.0.2\nserver.1=127.0.0.1:2888:3888\nserver.2=127.0.0.2:2888:3888\nserver.3=127.0.0.3:2888:3888\n"
)

type drainCall struct {
	command  string
	answered bool
	runAs    string
}

type drainHost struct {
	mu      sync.Mutex
	serving map[string]bool
	pending int
	calls   []drainCall
}

func newDrainHost() *drainHost {
	return &drainHost{serving: map[string]bool{drainFollower: true, drainSelf: true, drainLeader: true}, pending: -1}
}

func (h *drainHost) stopAfterOneProbe() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pending = 1
}

func (h *drainHost) withFollowersOnly() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.serving[drainLeader] = false
}

func (h *drainHost) run(_ context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	argv := append([]string{path}, arguments...)
	account := ""
	if path == entry.SudoPath {
		switch {
		case len(argv) >= 5 && argv[1] == entry.NonInteractive && argv[2] == "-u":
			account = argv[3]
			argv = argv[4:]
		case len(argv) >= 3 && argv[1] == entry.NonInteractive:
			argv = argv[2:]
		default:
			return "", "", errors.New("the command did not use the declared run-as form")
		}
		path = argv[0]
	}
	line := strings.Join(argv, " ")
	switch {
	case path == entry.SystemctlPath && len(argv) == 3 && argv[1] == "stop":
		h.calls = append(h.calls, drainCall{command: line, answered: true, runAs: account})
		return drainStopStdout, drainStopStderr, nil
	case path == "/usr/bin/cat" && len(argv) == 2 && argv[1] == drainConfigPath:
		h.calls = append(h.calls, drainCall{command: line, answered: true, runAs: account})
		return drainConfig, "", nil
	case path == "/usr/bin/cat" && len(argv) == 2 && argv[1] == drainMyIDPath:
		h.calls = append(h.calls, drainCall{command: line, answered: true, runAs: account})
		return "2\n", "", nil
	case path == "/usr/bin/nc" && len(argv) == 5:
		address := argv[3]
		answered := h.serving[address]
		if answered && address == drainSelf && h.pending == 0 {
			h.serving[drainSelf] = false
			answered = false
		} else if answered && address == drainSelf && h.pending > 0 {
			h.pending--
		}
		h.calls = append(h.calls, drainCall{command: line, answered: answered, runAs: account})
		if !answered {
			return "", "", agentclient.Exit{Status: 1}
		}
		return drainProbeAnswer, "", nil
	}
	return "", "", errors.New("the host does not know the command " + line)
}

func (h *drainHost) snapshot() []drainCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]drainCall{}, h.calls...)
}

type managerRoute struct {
	mu  sync.Mutex
	ran []string
}

func (r *managerRoute) Run(_ context.Context, argv []string, _ []byte) (adapter.Result, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ran = append(r.ran, strings.Join(argv, " "))
	return adapter.Result{}, errors.New("a role operation reached the manager's own target")
}

func (r *managerRoute) commands() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.ran...)
}

type drainFixture struct {
	*fixture
	host         *drainHost
	executor     agentclient.Executor
	managerRoute *managerRoute
}

func newDrainFixture(t *testing.T, db *store.DB) *drainFixture {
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
	definitions, err := definition.LoadAll("../../contracts/definitions", definitionSchema)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	declaration, declared := definitions.Lookup(zookeeper.Identity())
	if !declared {
		t.Fatal("the shipped definitions carry no zookeeper at major 1")
	}
	pinned, err := distribution.Load(distributionManifestPath, distributionSchemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	reference, err := pinned.Resolve(zookeeper.Artifact)
	if err != nil {
		t.Fatalf("resolve the zookeeper bundle: %v", err)
	}
	selected, err := zookeeper.New(declaration, zookeeper.Options{PayloadRoot: reference.PayloadRoot})
	if err != nil {
		t.Fatalf("build the zookeeper adapter: %v", err)
	}
	adapters, err := adapter.NewRegistry(selected)
	if err != nil {
		t.Fatalf("register the zookeeper adapter: %v", err)
	}
	commands, err := agentcommand.New(agentcommand.Options{
		Operations: operations,
		Attempts:   attempts,
		Interval:   10 * time.Millisecond,
		Timeout:    60 * time.Second,
	})
	if err != nil {
		t.Fatalf("build the command service: %v", err)
	}
	components, err := component.New(component.Options{
		Inventory:   inventoryService,
		Attempts:    attempts,
		Operations:  operations,
		Definitions: definitions,
		Adapters:    adapters,
		Target:      app.ComponentTarget(commands),
		DB:          db,
	})
	if err != nil {
		t.Fatalf("build the component service: %v", err)
	}

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	host := newDrainHost()

	registry := app.Registry(app.Dependencies{
		Store:     db,
		Auth:      service,
		Inventory: inventoryService,
		Operation: operations,
		Component: components,
	})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	return &drainFixture{
		fixture:      &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts},
		host:         host,
		executor:     agentclient.Executor{Admission: privilege.Admit(manifest), Run: host.run},
		managerRoute: &managerRoute{},
	}
}

func (f *drainFixture) standInForTheHost(t *testing.T) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		for ctx.Err() == nil {
			claimed, err := f.attempts.Claim(ctx, attempt.ClaimInput{AgentID: drainAgentID, Host: drainHostName})
			if err != nil {
				return
			}
			if !claimed.HasWork {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			decision, err := f.attempts.Ack(ctx, drainAgentID, claimed.AttemptID, claimed.Fence)
			if err != nil || !decision.Accepted {
				return
			}
			worked := f.executor.Execute(ctx, &agentv1.Effect{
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
			if _, err := f.attempts.Result(ctx, attempt.ResultInput{
				AgentID:           drainAgentID,
				AttemptID:         claimed.AttemptID,
				Fence:             claimed.Fence,
				Outcome:           outcome,
				RefusalKind:       worked.RefusalKind,
				Probe:             worked.Probe,
				ObservedState:     worked.ObservedState,
				Operation:         worked.Operation,
				Command:           worked.Command,
				MissingList:       worked.MissingList,
				ExitStatus:        worked.ExitStatus,
				Stdout:            worked.Stdout,
				Stderr:            worked.Stderr,
				StdoutTruncated:   worked.StdoutTruncated,
				StderrTruncated:   worked.StderrTruncated,
				MissingPrivileges: worked.MissingPrivileges,
			}); err != nil {
				return
			}
		}
	}()
}

func (f *drainFixture) seedHost(t *testing.T, token string) string {
	t.Helper()

	cluster := submit(t, f.fixture, token, clustersPath, map[string]any{"name": clusterA})
	if cluster.Status != http.StatusCreated {
		t.Fatalf("create cluster = %d (%s)", cluster.Status, cluster.Raw)
	}
	host := submit(t, f.fixture, token, hostsPath(clusterA), map[string]any{
		"dns_name":                 drainHostName,
		"ssh_host_key_fingerprint": drainFingerprint,
		"intended_roles":           []map[string]any{roleReference(drainRole, drainInstance)},
	})
	if host.Status != http.StatusCreated {
		t.Fatalf("create host = %d (%s)", host.Status, host.Raw)
	}
	return field(t, host, "host_id")
}

func drainOperationsPath(hostID string) string {
	return componentOperationsPath(clusterA, hostID, drainService, drainRole, drainInstance)
}

func drainStatePath(hostID string) string {
	return hostsPath(clusterA) + "/" + hostID + "/components/" + drainService + "/roles/" + drainRole + "/instances/" + drainInstance + "/state"
}

func (f *drainFixture) submitOperation(t *testing.T, token, hostID, key string, wanted adapter.Operation) string {
	t.Helper()

	submitted := submit(t, f.fixture, token, drainOperationsPath(hostID), map[string]any{
		"idempotency_key": key,
		"operation":       string(wanted),
	})
	if submitted.Status != http.StatusAccepted {
		t.Fatalf("submit %s = %d (%s)", wanted, submitted.Status, submitted.Raw)
	}
	return submittedOperationID(t, submitted)
}

func (f *drainFixture) runOperation(t *testing.T, token, hostID, operationID string) apiResponse {
	t.Helper()

	response := f.do(t, newClient(t), http.MethodPost, componentExecutionPath(clusterA, hostID, drainService, drainRole, drainInstance, operationID), nil, bearer(token))
	if response.Status != http.StatusOK {
		t.Fatalf("run the operation = %d (%s)", response.Status, response.Raw)
	}
	return response
}

func (f *drainFixture) readOperation(t *testing.T, token, hostID, operationID string) map[string]any {
	t.Helper()

	response := read(t, f.fixture, token, componentOperationPath(clusterA, hostID, drainService, drainRole, drainInstance, operationID))
	if response.Status != http.StatusOK {
		t.Fatalf("read the operation = %d (%s)", response.Status, response.Raw)
	}
	return response.Body
}

func (f *drainFixture) readState(t *testing.T, token, hostID string) apiResponse {
	t.Helper()

	return read(t, f.fixture, token, drainStatePath(hostID))
}
