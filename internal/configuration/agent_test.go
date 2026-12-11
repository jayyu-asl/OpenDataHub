package configuration_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/agenttarget"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/configuration"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const (
	sudoPath      = "/usr/bin/sudo"
	installPath   = "/usr/bin/install"
	teePath       = "/usr/bin/tee"
	systemctlPath = "/usr/bin/systemctl"
	agentIdentity = "agent-a"
)

type fakeHost struct {
	mutex   sync.Mutex
	files   map[string]string
	written []string
	calls   []string
	keep    bool
}

func newFakeHost() *fakeHost {
	return &fakeHost{files: map[string]string{}, keep: true}
}

func (h *fakeHost) run(_ context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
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
	case installPath:
		return h.install(argv[1:])
	case teePath:
		if len(argv) != 2 {
			return "", "tee: wrong number of arguments", agentclient.Exit{Status: 1}
		}
		h.files[argv[1]] = string(stdin)
		h.written = append(h.written, argv[1])
		return string(stdin), "", nil
	case catPath:
		content, found := h.files[argv[len(argv)-1]]
		if !found {
			return "", "cat: no such file", agentclient.Exit{Status: 1}
		}
		return content, "", nil
	case systemctlPath:
		if len(argv) > 1 && argv[1] == "is-active" {
			return "active\n", "", nil
		}
		return "", "", nil
	}
	return "", "command not found", agentclient.Exit{Status: 127}
}

func (h *fakeHost) install(arguments []string) (string, string, error) {
	operands := []string{}
	for index := 0; index < len(arguments); index++ {
		switch arguments[index] {
		case "-d":
			return "", "", nil
		case "-m", "-o", "-g":
			index++
		default:
			operands = append(operands, arguments[index])
		}
	}
	if len(operands) != 2 {
		return "", "install: wrong number of operands", agentclient.Exit{Status: 1}
	}
	staged, destination := operands[0], operands[1]
	if !h.keep {
		h.files[destination] = ""
		return "", "", nil
	}
	content, found := h.files[staged]
	if !found {
		return "", "install: cannot stat the staged file", agentclient.Exit{Status: 1}
	}
	h.files[destination] = content
	h.written = append(h.written, destination)
	return "", "", nil
}

func (h *fakeHost) content(path string) string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return h.files[path]
}

func (h *fakeHost) set(path, content string) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	h.files[path] = content
}

func (h *fakeHost) writtenPaths() []string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return append([]string{}, h.written...)
}

func (h *fakeHost) commands() []string {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	return append([]string{}, h.calls...)
}

func normalised(calls []string) []string {
	commands := make([]string, 0, len(calls))
	for _, call := range calls {
		command := call
		if strings.HasPrefix(command, entry.SudoPath+" "+entry.NonInteractive+" ") {
			command = strings.TrimPrefix(command, entry.SudoPath+" "+entry.NonInteractive+" ")
		}
		commands = append(commands, command)
	}
	return commands
}

func (h *fakeHost) ran(command string) bool {
	for _, call := range h.commands() {
		if call == command || strings.HasSuffix(call, " "+command) {
			return true
		}
	}
	return false
}

type directTarget struct {
	host *fakeHost
}

func (t directTarget) Run(ctx context.Context, argv []string, stdin []byte) (adapter.Result, error) {
	if len(argv) == 0 {
		return adapter.Result{}, errors.New("configuration: the stand-in host runs no empty command")
	}
	stdout, stderr, err := t.host.run(ctx, stdin, argv[0], argv[1:]...)
	result := adapter.Result{Stdout: stdout, Stderr: stderr}
	var exit agentclient.Exit
	if errors.As(err, &exit) {
		result.ExitCode = int(exit.Status)
		return result, nil
	}
	if err != nil {
		return adapter.Result{}, err
	}
	return result, nil
}

type agent struct {
	attempts  *attempt.Manager
	admission privilege.Admission
	ctx       context.Context
	mutex     sync.Mutex
	hosts     map[string]*fakeHost
	serving   map[string]bool
	failures  []string
}

func newAgent(ctx context.Context, attempts *attempt.Manager, manifest rolemanifest.Manifest) *agent {
	return &agent{
		attempts:  attempts,
		admission: privilege.Admit(manifest),
		ctx:       ctx,
		hosts:     map[string]*fakeHost{},
		serving:   map[string]bool{},
	}
}

func (a *agent) hostname(name string) *fakeHost {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if known, found := a.hosts[name]; found {
		return known
	}
	host := newFakeHost()
	a.hosts[name] = host
	return host
}

func (a *agent) serve(names ...string) {
	for _, name := range names {
		host := a.hostname(name)
		a.mutex.Lock()
		_, running := a.serving[name]
		if !running {
			a.serving[name] = true
		}
		a.mutex.Unlock()
		if running {
			continue
		}
		go a.loop(name, host)
	}
}

func (a *agent) loop(host string, fake *fakeHost) {
	executor := agentclient.Executor{Admission: a.admission, Run: fake.run}
	for {
		if a.ctx.Err() != nil {
			return
		}
		claimed, err := a.attempts.Claim(a.ctx, attempt.ClaimInput{AgentID: agentIdentity, Host: host})
		if err == nil && claimed.HasWork {
			if admitted, err := a.attempts.Ack(a.ctx, agentIdentity, claimed.AttemptID, claimed.Fence); err != nil || !admitted.Accepted {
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

func (a *agent) deliver(executor agentclient.Executor, claimed attempt.Claimed, host string) {
	work := &agentv1.Effect{
		Kind:   claimed.Effect.Kind,
		Unit:   claimed.Effect.Unit,
		Target: claimed.Effect.Target,
		Argv:   claimed.Effect.Argv,
		Stdin:  claimed.Effect.Stdin,
	}
	worked := executor.Execute(a.ctx, work, claimed.Probe)
	outcome := effect.OutcomeObserved
	if worked.RefusalKind != "" {
		outcome = effect.OutcomeFailed
	}
	decision, err := a.attempts.Result(a.ctx, attempt.ResultInput{
		AgentID:           agentIdentity,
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

func (a *agent) fail(reason string) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.failures = append(a.failures, reason)
}

type placing struct {
	service      *configuration.Service
	attempts     *attempt.Manager
	manifest     rolemanifest.Manifest
	agent        *agent
	throughAgent bool
}

func newPlacing(t *testing.T, db *store.DB, observation configuration.ObservationBinder) placing {
	t.Helper()
	return newConfiguration(t, db, observation, false, nil)
}

func newAgentPlacing(t *testing.T, db *store.DB) placing {
	t.Helper()
	return newAgentPlacingDerived(t, db, nil, nil)
}

func newAgentPlacingDerived(t *testing.T, db *store.DB, observation configuration.ObservationBinder, derive func(*rolemanifest.Manifest)) placing {
	t.Helper()
	return newConfiguration(t, db, observation, true, derive)
}

func newConfiguration(t *testing.T, db *store.DB, observation configuration.ObservationBinder, throughAgent bool, derive func(*rolemanifest.Manifest)) placing {
	t.Helper()

	manifest, err := rolemanifest.Load(roleManifestPath, roleSchemaPath)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	if derive != nil {
		derive(&manifest)
	}
	registry, err := definition.LoadAll(definitionsDir, definitionSchema)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	attempts, err := attempt.New(attempt.Options{DB: db, Epoch: stubEpoch{}, Derivation: privilege.NewDerivation(manifest)})
	if err != nil {
		t.Fatalf("build the attempt engine: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: stubEpoch{}, Attempts: attempts, Derivation: privilege.NewDerivation(manifest)})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	hosts, err := inventory.New(inventory.Options{DB: db, Epoch: stubEpoch{}})
	if err != nil {
		t.Fatalf("build the inventory service: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	standing := newAgent(ctx, attempts, manifest)
	target := placementTarget(t, operations, attempts)
	if !throughAgent {
		target = func(ctx context.Context, request configuration.TargetRequest) (adapter.Target, error) {
			return directTarget{host: standing.hostname(request.Host.DNSName)}, nil
		}
	}
	service, err := configuration.New(configuration.Options{
		DB:             db,
		Definitions:    registry,
		DefinitionRoot: definitionsDir,
		Operations:     operations,
		Attempts:       attempts,
		Inventory:      hosts,
		Manifest:       &manifest,
		Target:         target,
		Observation:    observation,
		Epoch:          stubEpoch{},
	})
	if err != nil {
		t.Fatalf("build the configuration service: %v", err)
	}
	if throughAgent {
		standing.serve(zkHostA, zkHostB, zkHostC)
	}
	return placing{service: service, attempts: attempts, manifest: manifest, agent: standing, throughAgent: throughAgent}
}

func (p placing) host(host string) *fakeHost {
	return p.agent.hostname(host)
}

func (p placing) voters() []*fakeHost {
	return []*fakeHost{p.host(zkHostA), p.host(zkHostB), p.host(zkHostC)}
}

func (p placing) staged(path string) string {
	return p.manifest.ConfigurationStagingPath("zookeeper", zookeeperRole, path)
}

func (p placing) requireStandingAgent(t *testing.T) {
	t.Helper()
	p.agent.mutex.Lock()
	defer p.agent.mutex.Unlock()
	for _, failure := range p.agent.failures {
		t.Fatalf("the standing Agent failed: %s", failure)
	}
}

func (p placing) rekey(previous, renamed string) {
	p.agent.mutex.Lock()
	carried, found := p.agent.hosts[previous]
	if found {
		p.agent.hosts[renamed] = carried
	}
	p.agent.mutex.Unlock()
	if !found {
		return
	}
	if p.throughAgent {
		p.agent.serve(renamed)
	}
}

func (p placing) setEvery(path, content string) {
	for _, host := range p.voters() {
		host.set(path, content)
	}
}

func placementTarget(t *testing.T, operations *operation.Service, attempts *attempt.Manager) configuration.TargetBinder {
	t.Helper()

	commands, err := agentcommand.New(agentcommand.Options{
		Operations: operations,
		Attempts:   attempts,
		Interval:   2 * time.Millisecond,
		Timeout:    120 * time.Second,
	})
	if err != nil {
		t.Fatalf("build the command service: %v", err)
	}
	return func(ctx context.Context, request configuration.TargetRequest) (adapter.Target, error) {
		return agenttarget.New(agenttarget.Options{
			Commands:      commands,
			Scope:         request.Cluster,
			Hostname:      request.Host.DNSName,
			Operation:     request.Operation,
			Actor:         request.Actor,
			Effective:     request.Effective,
			CorrelationID: request.CorrelationID,
		}), nil
	}
}
