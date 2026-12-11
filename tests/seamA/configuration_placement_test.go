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
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/agenttarget"
	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/auth"
	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	placementSudo       = "/usr/bin/sudo"
	placementInstall    = "/usr/bin/install"
	placementTee        = "/usr/bin/tee"
	placementCat        = "/usr/bin/cat"
	placementSystemctl  = "/usr/bin/systemctl"
	placementAgentID    = "agent-a"
	zooConfigPathInSeam = "/etc/zookeeper/zookeeper-voter/conf/zoo.cfg"
	placementStaged     = "/var/lib/odh-agent/configuration/zookeeper/zookeeper-voter/etc/zookeeper/zookeeper-voter/conf/zoo.cfg"
	placementStagedDir  = "/var/lib/odh-agent/configuration/zookeeper/zookeeper-voter/etc/zookeeper/zookeeper-voter/conf"
)

type placingHost struct {
	mutex   sync.Mutex
	files   map[string]string
	calls   []string
	written []string
}

func newPlacingHost() *placingHost {
	return &placingHost{files: map[string]string{}}
}

func (h *placingHost) run(_ context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
	h.mutex.Lock()
	defer h.mutex.Unlock()

	argv := append([]string{path}, arguments...)
	h.calls = append(h.calls, strings.Join(argv, " "))
	if path == entry.SudoPath {
		if len(argv) < 3 || argv[1] != entry.NonInteractive {
			return "", "sudo: a password is required", agentclient.Exit{Status: 1}
		}
		argv = argv[2:]
		if len(argv) > 1 && argv[0] == "-u" {
			argv = argv[2:]
		}
	}

	switch argv[0] {
	case placementInstall:
		operands := []string{}
		for index := 1; index < len(argv); index++ {
			switch argv[index] {
			case "-d":
				return "", "", nil
			case "-m", "-o", "-g":
				index++
			default:
				operands = append(operands, argv[index])
			}
		}
		if len(operands) != 2 {
			return "", "install: wrong number of operands", agentclient.Exit{Status: 1}
		}
		content, found := h.files[operands[0]]
		if !found {
			return "", "install: cannot stat the staged file", agentclient.Exit{Status: 1}
		}
		h.files[operands[1]] = content
		h.written = append(h.written, operands[1])
		return "", "", nil
	case placementTee:
		if len(argv) != 2 {
			return "", "tee: wrong number of arguments", agentclient.Exit{Status: 1}
		}
		h.files[argv[1]] = string(stdin)
		return string(stdin), "", nil
	case placementCat:
		content, found := h.files[argv[len(argv)-1]]
		if !found {
			return "", "cat: no such file", agentclient.Exit{Status: 1}
		}
		return content, "", nil
	case placementSystemctl:
		if len(argv) > 1 && argv[1] == "is-active" {
			return "active\n", "", nil
		}
		return "", "", nil
	}
	return "", "command not found", agentclient.Exit{Status: 127}
}

func (h *placingHost) content(path string) string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return h.files[path]
}

func (h *placingHost) set(path, content string) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.files[path] = content
}

func (h *placingHost) commands() []string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return append([]string{}, h.calls...)
}

func (h *placingHost) ran(command string) bool {
	for _, call := range h.commands() {
		if call == command || strings.HasSuffix(call, " "+command) {
			return true
		}
	}
	return false
}

type placingAgent struct {
	attempts  *attempt.Manager
	admission privilege.Admission
	ctx       context.Context
	mutex     sync.Mutex
	hosts     map[string]*placingHost
	serving   map[string]bool
	failures  []string
}

func newPlacingAgent(ctx context.Context, attempts *attempt.Manager, manifest rolemanifest.Manifest) *placingAgent {
	return &placingAgent{
		attempts:  attempts,
		admission: privilege.Admit(manifest),
		ctx:       ctx,
		hosts:     map[string]*placingHost{},
		serving:   map[string]bool{},
	}
}

func (a *placingAgent) hostname(name string) *placingHost {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if known, found := a.hosts[name]; found {
		return known
	}
	host := newPlacingHost()
	a.hosts[name] = host
	return host
}

func (a *placingAgent) serve(names ...string) {
	for _, name := range names {
		a.mutex.Lock()
		host, found := a.hosts[name]
		if !found {
			host = newPlacingHost()
			a.hosts[name] = host
		}
		running := a.serving[name]
		a.serving[name] = true
		a.mutex.Unlock()
		if running {
			continue
		}
		go a.loop(name, host)
	}
}

func (a *placingAgent) loop(host string, place *placingHost) {
	executor := agentclient.Executor{Admission: a.admission, Run: place.run}
	for {
		if a.ctx.Err() != nil {
			return
		}
		claimed, err := a.attempts.Claim(a.ctx, attempt.ClaimInput{AgentID: placementAgentID, Host: host})
		if err == nil && claimed.HasWork {
			if admitted, err := a.attempts.Ack(a.ctx, placementAgentID, claimed.AttemptID, claimed.Fence); err != nil || !admitted.Accepted {
				a.fail(host + ": the agent could not acknowledge " + claimed.TargetRef)
				continue
			}
			a.deliver(executor, claimed, host)
			continue
		}
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(time.Millisecond):
		}
	}
}

func (a *placingAgent) deliver(executor agentclient.Executor, claimed attempt.Claimed, host string) {
	worked := executor.Execute(a.ctx, &agentv1.Effect{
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
	decision, err := a.attempts.Result(a.ctx, attempt.ResultInput{
		AgentID:           placementAgentID,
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
		Source:            attempt.SourceAgent,
	})
	if err != nil {
		if a.ctx.Err() != nil {
			return
		}
		a.fail(host + ": the agent could not record the result of " + claimed.TargetRef + ": " + err.Error())
		return
	}
	if !decision.Accepted {
		a.fail(host + ": the manager refused the agent's result for " + claimed.TargetRef + ": " + decision.Reason)
	}
}

func (a *placingAgent) fail(reason string) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.failures = append(a.failures, reason)
}

func (a *placingAgent) requireServed(t *testing.T) {
	t.Helper()
	a.mutex.Lock()
	defer a.mutex.Unlock()
	for _, failure := range a.failures {
		t.Fatalf("the Agent standing in for the host failed: %s", failure)
	}
}

type placedFixture struct {
	*fixture
	agent *placingAgent
}

func newPlacedFixture(t *testing.T, db *store.DB) placedFixture {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the declared role manifest: %v", err)
	}
	authService, err := auth.New(auth.Options{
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
	definitions, err := definition.LoadAll(configurationDefinitionsPath, configurationDefinitionSchema)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: holdingEpoch{}, Derivation: privilege.NewDerivation(manifest)})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: holdingEpoch{}, Attempts: attempts, Derivation: privilege.NewDerivation(manifest)})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	commands, err := agentcommand.New(agentcommand.Options{
		Operations: operations,
		Attempts:   attempts,
		Interval:   2 * time.Millisecond,
		Timeout:    120 * time.Second,
	})
	if err != nil {
		t.Fatalf("build the command service: %v", err)
	}
	configurationService, err := configuration.New(configuration.Options{
		DB:             db,
		Definitions:    definitions,
		DefinitionRoot: configurationDefinitionsPath,
		Operations:     operations,
		Attempts:       attempts,
		Inventory:      inventoryService,
		Manifest:       &manifest,
		Target: func(ctx context.Context, request configuration.TargetRequest) (adapter.Target, error) {
			return agenttarget.New(agenttarget.Options{
				Commands:      commands,
				Scope:         request.Cluster,
				Hostname:      request.Host.DNSName,
				Operation:     request.Operation,
				Actor:         request.Actor,
				Effective:     request.Effective,
				CorrelationID: request.CorrelationID,
			}), nil
		},
		Epoch: holdingEpoch{},
	})
	if err != nil {
		t.Fatalf("build the configuration service: %v", err)
	}

	registry := app.Registry(app.Dependencies{
		Store:         db,
		Auth:          authService,
		Inventory:     inventoryService,
		Operation:     operations,
		Configuration: configurationService,
	})
	server := httptest.NewServer(registry.Handler(authService))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return placedFixture{
		fixture: &fixture{db: db, service: authService, server: server, client: newClient(t), guest: newClient(t), attempts: attempts},
		agent:   newPlacingAgent(ctx, attempts, manifest),
	}
}

func (f placedFixture) host(index int) *placingHost {
	return f.agent.hostname(hostName(index))
}

func (f placedFixture) voters() []*placingHost {
	return []*placingHost{f.host(0), f.host(1), f.host(2)}
}

func placementChangePath(version string) string {
	return configurationChangePath(configurationRole, version) + "/distribute"
}

func settledPlacement(t *testing.T, f placedFixture, csrfToken string) map[string]any {
	t.Helper()

	deadline := time.Now().Add(60 * time.Second)
	for {
		states := f.call(t, http.MethodGet, configurationPath(configurationRole)+"/states", nil, csrf(csrfToken))
		if states.Status != http.StatusOK {
			t.Fatalf("read the states = %d (%s)", states.Status, states.Raw)
		}
		pending, _ := states.Body["pending_restart"].(bool)
		if !pending {
			return states.Body
		}
		if time.Now().After(deadline) {
			t.Fatalf("the Agent never ran the restart: %s", states.Raw)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAConfigurationDistributionIsStagedInstalledAndReadBackOnlyByTheAgent(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newPlacedFixture(t, db)
		bootstrapAdministrator(t, f.fixture)
		administrator := signIn(t, f.fixture, managerUsername, managerPassword)
		administratorCSRF := csrf(field(t, administrator, "csrf_token"))
		seedZookeeperCluster(t, f.fixture, field(t, administrator, "csrf_token"), [][]string{{"zk1"}, {"zk2"}, {"zk3"}})
		f.agent.serve(hostName(0), hostName(1), hostName(2))

		submitted := f.call(t, http.MethodPost, configurationChangesPath(configurationRole), map[string]any{
			"idempotency_key": "zookeeper-placement",
			"baseline":        zookeeperValues(),
		}, administratorCSRF)
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit = %d (%s)", submitted.Status, submitted.Raw)
		}
		changeID := field(t, submitted, "change_id")

		distributed := f.call(t, http.MethodPost, placementChangePath("1"), nil, administratorCSRF)
		if distributed.Status != http.StatusAccepted {
			t.Fatalf("distribute = %d (%s)", distributed.Status, distributed.Raw)
		}
		if field(t, distributed, "change_id") != changeID || field(t, distributed, "operation_id") == "" {
			t.Fatalf("distribution = %s, want the submitted change and its operation", distributed.Raw)
		}
		if refused, _ := distributed.Body["refused"].(string); refused != "" {
			t.Fatalf("the distribution was refused: %s", distributed.Raw)
		}
		if restart := field(t, distributed, "restart_operation_id"); restart == "" {
			t.Fatalf("distribution = %s, want the restart intent it submitted", distributed.Raw)
		}
		steps, _ := distributed.Body["steps"].([]any)
		if len(steps) != 3 {
			t.Fatalf("steps = %d, want one per voter", len(steps))
		}

		instances := []string{"zk1", "zk2", "zk3"}
		for index, host := range f.voters() {
			if !host.ran(placementTee + " " + placementStaged) {
				t.Fatalf("voter %d staged nothing at %s: %v", index, placementStaged, host.commands())
			}
			if !host.ran(placementInstall + " -m 0644 -o root -g root " + placementStaged + " " + zooConfigPathInSeam) {
				t.Fatalf("voter %d did not run the emitted install entry: %v", index, host.commands())
			}
			if host.content(zooConfigPathInSeam) == "" {
				t.Fatalf("voter %d holds nothing at %s", index, zooConfigPathInSeam)
			}
			if !host.ran(placementCat + " " + zooConfigPathInSeam) {
				t.Fatalf("voter %d never read its effective digest back: %v", index, host.commands())
			}
			for _, call := range host.commands() {
				if !placementCall(call) {
					t.Fatalf("voter %d was asked for %q, which is no placement command the agent issued for %s", index, call, instances[index])
				}
			}
		}
		if !f.host(0).ran(placementInstall + " -d -m 0700 -o odh-agent -g odh-agent " + placementStagedDir) {
			t.Fatalf("the staging directory was never created for the agent: %v", f.host(0).commands())
		}
		f.agent.requireServed(t)

		states := f.call(t, http.MethodGet, configurationPath(configurationRole)+"/states", nil, csrf(field(t, administrator, "csrf_token")))
		if states.Status != http.StatusOK {
			t.Fatalf("read the states = %d (%s)", states.Status, states.Raw)
		}
		placedStates, _ := states.Body["instances"].([]any)
		if len(placedStates) != 3 {
			t.Fatalf("states = %s, want one per voter", states.Raw)
		}
		for _, entry := range placedStates {
			instance, _ := entry.(map[string]any)
			desired, _ := instance["desired"].(map[string]any)
			distributedDigits, _ := instance["distributed"].(map[string]any)
			effective, _ := instance["effective"].(map[string]any)
			if len(desired) != 1 || len(distributedDigits) != 1 {
				t.Fatalf("instance state = %v, want one desired and one distributed digest", instance)
			}
			if desired[zooConfigPathInSeam] != distributedDigits[zooConfigPathInSeam] {
				t.Fatalf("instance state = %v, want the placed digest back at the desired one", instance)
			}
			if len(effective) != 0 {
				t.Fatalf("instance state = %v reads an effective digest without a satisfied component report", instance)
			}
		}

		settled := settledPlacement(t, f, field(t, administrator, "csrf_token"))
		settledInstances, _ := settled["instances"].([]any)
		for _, entry := range settledInstances {
			instance, _ := entry.(map[string]any)
			if pending, _ := instance["pending_restart"].(bool); pending {
				t.Fatalf("instance state = %v stays pending the restart the Agent ran", instance)
			}
			if instance["restart_state"] != configuration.RestartSucceeded {
				t.Fatalf("instance state = %v, want the restart the Agent reported", instance)
			}
		}
		for index, host := range f.voters() {
			if !host.ran(placementSystemctl + " restart odh-zookeeper-voter-" + instances[index] + ".service") {
				t.Fatalf("voter %d did not run the restart: %v", index, host.commands())
			}
			if calls := host.commands(); len(calls) != 6 {
				t.Fatalf("voter %d was asked for %v, want the placement's four and the restart's own two", index, calls)
			}
		}
		f.agent.requireServed(t)
	})
}

func TestAConfigurationDriftRefusesDistributionAndTheRestoreReObservesByTheAgent(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newPlacedFixture(t, db)
		bootstrapAdministrator(t, f.fixture)
		administrator := signIn(t, f.fixture, managerUsername, managerPassword)
		administratorCSRF := csrf(field(t, administrator, "csrf_token"))
		seedZookeeperCluster(t, f.fixture, field(t, administrator, "csrf_token"), [][]string{{"zk1"}, {"zk2"}, {"zk3"}})
		f.agent.serve(hostName(0), hostName(1), hostName(2))

		submitted := f.call(t, http.MethodPost, configurationChangesPath(configurationRole), map[string]any{
			"idempotency_key": "zookeeper-drift",
			"baseline":        zookeeperValues(),
		}, administratorCSRF)
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit = %d (%s)", submitted.Status, submitted.Raw)
		}
		distributed := f.call(t, http.MethodPost, placementChangePath("1"), nil, administratorCSRF)
		if distributed.Status != http.StatusAccepted {
			t.Fatalf("distribute = %d (%s)", distributed.Status, distributed.Raw)
		}
		settledPlacement(t, f, field(t, administrator, "csrf_token"))
		approved := f.host(0).content(zooConfigPathInSeam)

		handEdit := "clientPort=9999\n"
		f.host(0).set(zooConfigPathInSeam, handEdit)

		verified := f.call(t, http.MethodPost, configurationPath(configurationRole)+"/drift/verify", nil, administratorCSRF)
		if verified.Status != http.StatusOK {
			t.Fatalf("verify = %d (%s)", verified.Status, verified.Raw)
		}
		drifted, _ := verified.Body["drifted_files"].(float64)
		if int(drifted) != 1 {
			t.Fatalf("verify = %s, want the hand-edited file of the voter whose host was edited", verified.Raw)
		}
		issueCount := len(f.host(0).commands())
		listed := f.call(t, http.MethodGet, configurationPath(configurationRole)+"/drift", nil, administratorCSRF)
		if listed.Status != http.StatusOK {
			t.Fatalf("list the drift = %d (%s)", listed.Status, listed.Raw)
		}
		drifts, _ := listed.Body["drifts"].([]any)
		var driftID, confirmed string
		for _, item := range drifts {
			drift, _ := item.(map[string]any)
			if drift["instance"] == "zk1" && drift["state"] == configuration.DriftOpen {
				driftID, _ = drift["drift_id"].(string)
				confirmed, _ = drift["observed_digest"].(string)
			}
		}
		if driftID == "" || confirmed == "" {
			t.Fatalf("drift = %s, want zk1's open drift with the digest the host carries", listed.Raw)
		}

		refused := f.call(t, http.MethodPost, placementChangePath("1"), nil, administratorCSRF)
		requireRefusal(t, refused, http.StatusPreconditionFailed, api.CodePreconditionFailed)
		if code, params := refusal(t, refused); params["reason"] != configuration.ReasonDriftPending || params["instance"] != "zk1" {
			t.Fatalf("refusal = %s %v, want the open drift of zk1 named", code, params)
		}
		if issued := len(f.host(0).commands()) - issueCount; issued != 0 {
			t.Fatalf("the refused distribution issued %d commands, want none while the drift is open", issued)
		}
		if f.host(0).content(zooConfigPathInSeam) != handEdit {
			t.Fatal("the refused distribution overwrote the deliberate intervention")
		}

		issueCount = len(f.host(0).commands())
		restored := f.call(t, http.MethodPost, configurationPath(configurationRole)+"/drift/"+driftID+"/restore", map[string]any{
			"idempotency_key":          "restore-through-the-agent",
			"approved_observed_digest": confirmed,
		}, administratorCSRF)
		if restored.Status != http.StatusOK {
			t.Fatalf("restore = %d (%s)", restored.Status, restored.Raw)
		}
		body, _ := restored.Body["drift"].(map[string]any)
		if body["state"] != configuration.DriftRestored || body["confirmed_by"] != managerUsername {
			t.Fatalf("restored = %s, want the drift recorded as restored by the operator who confirmed it", restored.Raw)
		}
		if body["observed_digest"] != body["expected_digest"] {
			t.Fatalf("restored = %s, want the observed digest back at the confirmed one", restored.Raw)
		}
		issued := f.host(0).commands()[issueCount:]
		read, written := -1, -1
		for index, call := range issued {
			if strings.HasSuffix(call, placementCat+" "+zooConfigPathInSeam) && read < 0 {
				read = index
			}
			if strings.HasSuffix(call, placementTee+" "+placementStaged) && written < 0 {
				written = index
			}
		}
		if read < 0 || written < 0 {
			t.Fatalf("the restore issued %v, want a readback before the staged write", issued)
		}
		if read > written {
			t.Fatalf("the restore wrote before it re-observed: %v", issued)
		}
		if f.host(0).content(zooConfigPathInSeam) != approved {
			t.Fatal("the restore did not write the confirmed content back through the agent")
		}
		f.agent.requireServed(t)
	})
}

func placementCall(call string) bool {
	command := call
	if strings.HasPrefix(command, placementSudo+" -n ") {
		command = strings.TrimPrefix(command, placementSudo+" -n ")
	}
	for _, expected := range []string{
		placementInstall + " -d -m 0700 -o odh-agent -g odh-agent " + placementStagedDir,
		placementTee + " " + placementStaged,
		placementInstall + " -m 0644 -o root -g root " + placementStaged + " " + zooConfigPathInSeam,
		placementCat + " " + zooConfigPathInSeam,
		placementSystemctl + " restart odh-zookeeper-voter-zk1.service",
		placementSystemctl + " restart odh-zookeeper-voter-zk2.service",
		placementSystemctl + " restart odh-zookeeper-voter-zk3.service",
		placementSystemctl + " is-active odh-zookeeper-voter-zk1.service",
		placementSystemctl + " is-active odh-zookeeper-voter-zk2.service",
		placementSystemctl + " is-active odh-zookeeper-voter-zk3.service",
	} {
		if command == expected {
			return true
		}
	}
	return false
}
