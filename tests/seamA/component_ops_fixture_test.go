package seama_test

import (
	"context"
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
	opsService      = zookeeper.ID
	opsRole         = zookeeper.Role
	opsInstance     = "zk2"
	opsHostName     = "zk2.example.test"
	opsFingerprint  = "SHA256:9f8e7d6c5b4a39281706f5e4d3c2b1a09f8e7d6c5b4a39281706f5e4d3c2b1a0"
	opsAgentID      = "agent-ops-zk2"
	opsConfigPath   = "/etc/zookeeper/zookeeper-voter/conf/zoo.cfg"
	opsMyIDPath     = "/var/lib/odh-zookeeper/zk2/myid"
	opsConfigDir    = "/etc/zookeeper/zookeeper-voter/conf"
	opsLogDir       = "/var/log/odh-zookeeper"
	opsPort         = "2181"
	opsSelf         = "127.0.0.2"
	opsAccount      = "odh-zookeeper"
	opsActuator     = "odh-zookeeper-actuator-zookeeper-setquota@zk2.service"
	opsAgentAccount = "odh-agent"
	opsQuota        = "1000"
	opsServing      = "Zookeeper version: 3.10.0\nMode: follower\n"
	opsStopped      = "ZooKeeper JMX enabled by default\nStopping zookeeper ... STOPPED\n"
	opsConfig       = "tickTime=2000\ninitLimit=10\nsyncLimit=5\nadmin.enableServer=false\ndataDir=/var/lib/odh-zookeeper/zk2\nclientPort=2181\nclientPortAddress=127.0.0.2\nserver.1=127.0.0.1:2888:3888\nserver.2=127.0.0.2:2888:3888\nserver.3=127.0.0.3:2888:3888\n"
)

type opsCall struct {
	command string
	account string
}

type opsHost struct {
	mutex       sync.Mutex
	payload     string
	installed   bool
	directories map[string]string
	serving     bool
	quota       string
	calls       []opsCall
	unitRuns    []string
}

func newOpsHost() *opsHost {
	return &opsHost{directories: map[string]string{}}
}

func (h *opsHost) start() {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.serving = true
}

func (h *opsHost) stopServing() {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.serving = false
}

func (h *opsHost) quotaHeld() string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return h.quota
}

func (h *opsHost) run(_ context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
	h.mutex.Lock()
	defer h.mutex.Unlock()

	argv := append([]string{path}, arguments...)
	account := opsAgentAccount
	if path == entry.SudoPath {
		if len(argv) < 3 || argv[1] != entry.NonInteractive {
			return "", "sudo: a password is required", agentclient.Exit{Status: 1}
		}
		account = "root"
		argv = argv[2:]
		if len(argv) > 1 && argv[0] == "-u" {
			account = argv[1]
			argv = argv[2:]
		}
	}
	h.calls = append(h.calls, opsCall{command: strings.Join(argv, " "), account: account})

	switch {
	case argv[0] == entry.InstallPath:
		return h.install(argv)
	case argv[0] == "/usr/bin/test" && len(argv) == 3 && argv[1] == "-x":
		if h.installed {
			return "", "", nil
		}
		return "", "", agentclient.Exit{Status: 1}
	case argv[0] == "/usr/bin/stat" && len(argv) == 4 && argv[1] == "-c":
		observed, found := h.directories[argv[3]]
		if !found {
			return "", "", agentclient.Exit{Status: 1}
		}
		return observed + "\n", "", nil
	case argv[0] == "/usr/bin/cat" && len(argv) == 2 && argv[1] == opsConfigPath:
		return opsConfig, "", nil
	case argv[0] == "/usr/bin/cat" && len(argv) == 2 && argv[1] == opsMyIDPath:
		return "2\n", "", nil
	case argv[0] == "/usr/bin/nc" && len(argv) == 5:
		if argv[3] == opsSelf && h.serving {
			return opsServing, "", nil
		}
		return "", "", agentclient.Exit{Status: 1}
	case argv[0] == entry.SystemctlPath && len(argv) == 3 && argv[1] == "stop":
		h.serving = false
		return opsStopped, "", nil
	case argv[0] == entry.SystemctlPath && len(argv) == 3 && argv[1] == "start" && argv[2] == opsActuator:
		h.quota = opsQuota
		h.unitRuns = append(h.unitRuns, strings.Join([]string{
			h.payload + "/bin/zkCli.sh",
			"-server", "127.0.0.1:2181", "setquota", "-n", opsQuota, "/zookeeper",
		}, " "))
		return "started\n", "", nil
	case strings.HasSuffix(argv[0], "/bin/zkCli.sh") && len(argv) == 5 && argv[3] == "listquota" && argv[4] == "/zookeeper":
		if h.quota == "" {
			return "Output stat for /zookeeper\n\nThe quota is not set.\n", "", nil
		}
		return "Output stat for /zookeeper\tcount=" + h.quota + ",bytes=0\n", "", nil
	}
	return "", "the host does not know the command " + strings.Join(argv, " "), agentclient.Exit{Status: 127}
}

func (h *opsHost) install(argv []string) (string, string, error) {
	mode, owner, group := "", "", ""
	directory := false
	operands := []string{}
	for index := 1; index < len(argv); index++ {
		switch argv[index] {
		case "-d":
			directory = true
		case "-m":
			index++
			mode = argv[index]
		case "-o":
			index++
			owner = argv[index]
		case "-g":
			index++
			group = argv[index]
		default:
			operands = append(operands, argv[index])
		}
	}
	if !directory || len(operands) != 1 {
		return "", "install: only one literal directory is expected", agentclient.Exit{Status: 1}
	}
	h.directories[operands[0]] = mode + " " + owner + " " + group
	h.installed = true
	return "", "", nil
}

func (h *opsHost) snapshot() ([]opsCall, []string) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return append([]opsCall{}, h.calls...), append([]string{}, h.unitRuns...)
}

type opsAgent struct {
	attempts  *attempt.Manager
	admission privilege.Admission
	host      *opsHost
	mutex     sync.Mutex
	failures  []string
}

func (a *opsAgent) serve(t *testing.T) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() {
		executor := agentclient.Executor{Admission: a.admission, Run: a.host.run}
		for ctx.Err() == nil {
			claimed, err := a.attempts.Claim(ctx, attempt.ClaimInput{AgentID: opsAgentID, Host: opsHostName})
			if err != nil {
				if ctx.Err() == nil {
					a.fail("the agent could not claim: " + err.Error())
				}
				return
			}
			if !claimed.HasWork {
				time.Sleep(5 * time.Millisecond)
				continue
			}
			acknowledged, err := a.attempts.Ack(ctx, opsAgentID, claimed.AttemptID, claimed.Fence)
			if err != nil || !acknowledged.Accepted {
				a.fail("the agent could not acknowledge " + claimed.TargetRef)
				continue
			}
			a.deliver(ctx, executor, claimed)
		}
	}()
}

func (a *opsAgent) deliver(ctx context.Context, executor agentclient.Executor, claimed attempt.Claimed) {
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
	decision, err := a.attempts.Result(ctx, attempt.ResultInput{
		AgentID:           opsAgentID,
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
	})
	if err != nil {
		if ctx.Err() == nil {
			a.fail("the agent could not record the result of " + claimed.TargetRef + ": " + err.Error())
		}
		return
	}
	if !decision.Accepted {
		a.fail("the manager refused the agent's result for " + claimed.TargetRef + ": " + decision.Reason)
	}
}

func (a *opsAgent) fail(reason string) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.failures = append(a.failures, reason)
}

func (a *opsAgent) requireServed(t *testing.T) {
	t.Helper()
	a.mutex.Lock()
	defer a.mutex.Unlock()
	for _, failure := range a.failures {
		t.Fatalf("the Agent standing in for the host failed: %s", failure)
	}
}

type opsExpectations struct {
	manifest  rolemanifest.Manifest
	admission privilege.Admission
	payload   string
	readback  []string
	setQuota  []string
	unitStart string
}

func opsDeclared(t *testing.T) opsExpectations {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	action, declared := manifest.NativeAction("zookeeper-setquota")
	if !declared {
		t.Fatal("the role manifest declares no zookeeper-setquota action")
	}
	pinned, err := distribution.Load(distributionManifestPath, distributionSchemaPath)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	reference, err := pinned.Resolve(zookeeper.Artifact)
	if err != nil {
		t.Fatalf("resolve the zookeeper bundle: %v", err)
	}
	bundle := reference.PayloadRoot + "/bin/zkCli.sh"
	return opsExpectations{
		manifest:  manifest,
		admission: privilege.Admit(manifest),
		payload:   reference.PayloadRoot,
		readback:  append([]string{bundle}, action.Readback.ArgumentsFor(opsInstance)...),
		setQuota:  append([]string{bundle}, action.ArgumentsFor(opsInstance)...),
		unitStart: entry.SystemctlPath + " start " + action.ActuatorUnitName(opsInstance),
	}
}

type opsFixture struct {
	*fixture
	host  *opsHost
	agent *opsAgent
	opsExpectations
}

func newOpsFixture(t *testing.T, db *store.DB) *opsFixture {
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

	declaredOps := opsDeclared(t)
	registry := app.Registry(app.Dependencies{
		Store:     db,
		Auth:      service,
		Inventory: inventoryService,
		Operation: operations,
		Component: components,
	})
	server := httptest.NewServer(registry.Handler(service))
	t.Cleanup(server.Close)

	host := newOpsHost()
	host.payload = declaredOps.payload
	agent := &opsAgent{attempts: attempts, admission: declaredOps.admission, host: host}
	return &opsFixture{
		fixture:         &fixture{db: db, service: service, server: server, client: newClient(t), guest: newClient(t), attempts: attempts},
		host:            host,
		agent:           agent,
		opsExpectations: declaredOps,
	}
}

func (f *opsFixture) seedHost(t *testing.T, token string) string {
	t.Helper()

	cluster := submit(t, f.fixture, token, clustersPath, map[string]any{"name": clusterA})
	if cluster.Status != http.StatusCreated {
		t.Fatalf("create cluster = %d (%s)", cluster.Status, cluster.Raw)
	}
	host := submit(t, f.fixture, token, hostsPath(clusterA), map[string]any{
		"dns_name":                 opsHostName,
		"ssh_host_key_fingerprint": opsFingerprint,
		"intended_roles":           []map[string]any{roleReference(opsRole, opsInstance)},
	})
	if host.Status != http.StatusCreated {
		t.Fatalf("create host = %d (%s)", host.Status, host.Raw)
	}
	return field(t, host, "host_id")
}

func opsOperationsPath(hostID string) string {
	return componentOperationsPath(clusterA, hostID, opsService, opsRole, opsInstance)
}

func opsStatePath(hostID string) string {
	return hostsPath(clusterA) + "/" + hostID + "/components/" + opsService + "/roles/" + opsRole + "/instances/" + opsInstance + "/state"
}

func opsCommandPath(hostID, operationID string) string {
	return componentOperationPath(clusterA, hostID, opsService, opsRole, opsInstance, operationID) + "/command"
}

func (f *opsFixture) submitOperation(t *testing.T, token, hostID, key string, wanted adapter.Operation) string {
	t.Helper()

	submitted := submit(t, f.fixture, token, opsOperationsPath(hostID), map[string]any{
		"idempotency_key": key,
		"operation":       string(wanted),
	})
	if submitted.Status != http.StatusAccepted {
		t.Fatalf("submit %s = %d (%s)", wanted, submitted.Status, submitted.Raw)
	}
	return submittedOperationID(t, submitted)
}

func (f *opsFixture) submitAction(t *testing.T, token, hostID, key, action string) string {
	t.Helper()

	submitted := submit(t, f.fixture, token, opsOperationsPath(hostID), map[string]any{
		"idempotency_key": key,
		"action":          action,
	})
	if submitted.Status != http.StatusAccepted {
		t.Fatalf("submit the %s action = %d (%s)", action, submitted.Status, submitted.Raw)
	}
	return submittedOperationID(t, submitted)
}

func (f *opsFixture) runOperation(t *testing.T, token, hostID, operationID string) apiResponse {
	t.Helper()

	response := f.do(t, newClient(t), http.MethodPost, componentExecutionPath(clusterA, hostID, opsService, opsRole, opsInstance, operationID), nil, bearer(token))
	if response.Status != http.StatusOK {
		t.Fatalf("run the operation = %d (%s)", response.Status, response.Raw)
	}
	return response
}

func (f *opsFixture) readOperation(t *testing.T, token, hostID, operationID string) map[string]any {
	t.Helper()

	response := read(t, f.fixture, token, componentOperationPath(clusterA, hostID, opsService, opsRole, opsInstance, operationID))
	if response.Status != http.StatusOK {
		t.Fatalf("read the operation = %d (%s)", response.Status, response.Raw)
	}
	return response.Body
}

func (f *opsFixture) readState(t *testing.T, token, hostID string) apiResponse {
	t.Helper()

	return read(t, f.fixture, token, opsStatePath(hostID))
}

func (f *opsFixture) readCommand(t *testing.T, token, hostID, operationID string) apiResponse {
	t.Helper()

	return read(t, f.fixture, token, opsCommandPath(hostID, operationID))
}

func (f *opsFixture) calls() []opsCall {
	calls, _ := f.host.snapshot()
	return calls
}

func (f *opsFixture) unitRuns() []string {
	_, runs := f.host.snapshot()
	return runs
}

func (f *opsFixture) accountOf(command string) (string, bool) {
	for _, call := range f.calls() {
		if call.command == command {
			return call.account, true
		}
	}
	return "", false
}

func (f *opsFixture) ran(prefix string) bool {
	for _, call := range f.calls() {
		if strings.HasPrefix(call.command, prefix) {
			return true
		}
	}
	return false
}
