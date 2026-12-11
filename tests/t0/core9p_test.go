package t0_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/zookeeper"
	"github.com/jayyu-asl/OpenDataHub/internal/app"
	"github.com/jayyu-asl/OpenDataHub/internal/component"
	"github.com/jayyu-asl/OpenDataHub/internal/containertest"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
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
	t0Definitions        = "../../contracts/definitions"
	t0DefinitionSchema   = "../../contracts/definitions/definition.schema.json"
	t0DefinitionID       = "zookeeper"
	t0Distribution       = "../../contracts/distribution/distribution-manifest.json"
	t0DistributionSchema = "../../contracts/distribution/distribution-manifest.schema.json"

	zkT0Image        = "odh-t0-core9p"
	zkT0Payload      = "/opt/zookeeper"
	zkT0Root         = "/srv"
	zkT0Role         = "zookeeper-voter"
	zkT0RoleAccount  = "odh-zookeeper"
	zkT0Instance     = "zk1"
	zkT0Host         = "zookeeper-host.example.test"
	zkT0Fingerprint  = "SHA256:2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f8091a"
	zkT0Budget       = 90 * time.Second
	zkT0RoleManifest = "../../contracts/roles/starter-set.json"
	zkT0RoleSchema   = "../../contracts/roles/role-manifest.schema.json"
	zkT0Config       = "/etc/zookeeper/zookeeper-voter/conf"
)

const zkT0Dockerfile = `FROM rockylinux:9
RUN dnf install -y -q java-17-openjdk-headless nmap-ncat tar gzip && dnf clean all
COPY apache-zookeeper-3.10.0-bin.tar.gz /tmp/zookeeper.tar.gz
RUN tar -xzf /tmp/zookeeper.tar.gz -C /opt \
 && mv /opt/apache-zookeeper-3.10.0-bin /opt/zookeeper \
 && rm -f /tmp/zookeeper.tar.gz
RUN groupadd -r odh-zookeeper && useradd -r -g odh-zookeeper -M -s /sbin/nologin odh-zookeeper
`

type zkT0Container struct {
	name string
}

func startZKT0Container(t *testing.T) *zkT0Container {
	t.Helper()

	image := containertest.Build(t, zkT0Image, zkT0Dockerfile, nil, containertest.ZooKeeper())
	name := fmt.Sprintf("odh-t0-core9p-%d", time.Now().UnixNano())
	output, err := exec.Command(containerEngine, "run", "-d", "--network", "none", "--name", name, image, "sleep", "infinity").CombinedOutput()
	if err != nil {
		t.Fatalf("the CORE-9P self-check could not start its ZooKeeper container: %v\n%s", err, output)
	}
	t.Cleanup(func() { _ = exec.Command(containerEngine, "rm", "-f", name).Run() })
	return &zkT0Container{name: name}
}

func (c *zkT0Container) exec(t *testing.T, stdin []byte, argv ...string) adapter.Result {
	t.Helper()

	arguments := []string{"exec"}
	if stdin != nil {
		arguments = append(arguments, "-i")
	}
	arguments = append(arguments, c.name)
	arguments = append(arguments, argv...)
	command := exec.Command(containerEngine, arguments...)
	if stdin != nil {
		command.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	result := adapter.Result{Stdout: stdout.String(), Stderr: stderr.String()}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		result.ExitCode = exit.ExitCode()
		return result
	}
	if err != nil {
		t.Fatalf("docker exec %v: %v", argv, err)
	}
	return result
}

func (c *zkT0Container) write(t *testing.T, path, content string) {
	t.Helper()

	if result := c.exec(t, []byte(content), "sh", "-c", "cat > "+path); result.ExitCode != 0 {
		t.Fatalf("write %s: %s%s", path, result.Stdout, result.Stderr)
	}
}

type zkT0Target struct {
	container *zkT0Container
	actuators map[string][]string
	voters    map[string][]string
}

func zkT0Actuators(declaration definition.Definition) map[string][]string {
	role, declared := declaration.Role(zkT0Role)
	if !declared {
		return nil
	}
	actuators := map[string][]string{}
	for _, action := range role.Actions {
		for _, instance := range action.Instances {
			argv := []string{zkT0Payload + "/" + action.Actuator.Executable}
			for _, argument := range action.Actuator.Arguments {
				argv = append(argv, strings.ReplaceAll(argument, definition.InstancePlaceholder, instance))
			}
			actuators[effect.ActuatorActionUnitName(declaration.ID, action.ID, instance)] = argv
		}
	}
	return actuators
}

func (t zkT0Target) Run(ctx context.Context, argv []string, stdin []byte) (adapter.Result, error) {
	if len(argv) == 3 && argv[0] == entry.SystemctlPath && argv[1] == "start" {
		if unit, declared := t.actuators[argv[2]]; declared {
			argv = append([]string{"/usr/sbin/runuser", "-u", zkT0RoleAccount, "--"}, unit...)
		}
	}
	if len(argv) == 3 && argv[0] == entry.SystemctlPath && argv[1] == "stop" {
		if stop, declared := t.voters[argv[2]]; declared {
			argv = stop
		}
	}
	arguments := []string{"exec"}
	if stdin != nil {
		arguments = append(arguments, "-i")
	}
	arguments = append(arguments, t.container.name)
	arguments = append(arguments, argv...)
	command := exec.CommandContext(ctx, containerEngine, arguments...)
	if stdin != nil {
		command.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err := command.Run()
	result := adapter.Result{Stdout: stdout.String(), Stderr: stderr.String()}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		result.ExitCode = exit.ExitCode()
		return result, nil
	}
	if err != nil {
		return adapter.Result{}, err
	}
	return result, nil
}

func zkT0Configuration(index string) string {
	return fmt.Sprintf(`tickTime=2000
initLimit=10
syncLimit=5
admin.enableServer=false
dataDir=%s/zk%s/var/lib/zookeeper
clientPort=2181
clientPortAddress=127.0.0.%s
server.1=127.0.0.1:2888:3888
server.2=127.0.0.2:2888:3888
server.3=127.0.0.3:2888:3888
`, zkT0Root, index, index)
}

func zkT0TargetVoters(declaration definition.Definition) map[string][]string {
	role, declared := declaration.Role(zkT0Role)
	if !declared {
		return nil
	}
	voters := map[string][]string{}
	for position, instance := range role.Instances.Values {
		voters[effect.RoleUnitName(role.Role, instance)] = []string{
			zkT0Payload + "/bin/zkServer.sh", "--config", zkT0Root + "/zk" + fmt.Sprint(position+1) + zkT0Config, "stop",
		}
	}
	return voters
}

func (c *zkT0Container) prepareEnsemble(t *testing.T) {
	t.Helper()

	for _, index := range []string{"1", "2", "3"} {
		root := zkT0Root + "/zk" + index
		if result := c.exec(t, nil, "install", "-d", "-m", "0755", "-o", "root", "-g", "root", root+zkT0Config); result.ExitCode != 0 {
			t.Fatalf("create the zk%s configuration directory: %s", index, result.Stderr)
		}
		if result := c.exec(t, nil, "install", "-d", "-m", "0755", "-o", "odh-zookeeper", "-g", "odh-zookeeper", root+"/var/lib/zookeeper"); result.ExitCode != 0 {
			t.Fatalf("create the zk%s data directory: %s", index, result.Stderr)
		}
		c.write(t, root+zkT0Config+"/zoo.cfg", zkT0Configuration(index))
		c.write(t, root+"/var/lib/zookeeper/myid", index+"\n")
		_, _ = exec.Command(containerEngine, "exec", "-i", c.name, zkT0Payload+"/bin/zkServer.sh", "--config", root+zkT0Config, "start").CombinedOutput()
	}
}

func (c *zkT0Container) serving(t *testing.T, address string) bool {
	t.Helper()

	result := c.exec(t, []byte("srvr"), "nc", "-w", "3", address, "2181")
	return result.ExitCode == 0 && strings.Contains(result.Stdout, "Mode:")
}

func (c *zkT0Container) waitForQuorum(t *testing.T) {
	t.Helper()

	deadline := time.Now().Add(zkT0Budget)
	for time.Now().Before(deadline) {
		if c.serving(t, "127.0.0.1") && c.serving(t, "127.0.0.2") && c.serving(t, "127.0.0.3") {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("the three ZooKeeper voters did not all answer srvr within %s", zkT0Budget)
}

func zkT0ComponentPath(hostID, suffix string) string {
	return "/api/v1/clusters/" + t0Cluster + "/hosts/" + hostID + "/components/" + t0DefinitionID +
		"/roles/" + zkT0Role + "/instances/" + zkT0Instance + suffix
}

func zkT0PlaceHost(t *testing.T, f *fixture, token string) string {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodPost, "/api/v1/clusters", map[string]any{"name": t0Cluster}, bearerHeader(token))
	if status != http.StatusCreated {
		t.Fatalf("create the cluster = %d (%s)", status, body)
	}
	status, body = f.do(t, f.client, http.MethodPost, "/api/v1/clusters/"+t0Cluster+"/hosts", map[string]any{
		"dns_name":                 zkT0Host,
		"ssh_host_key_fingerprint": zkT0Fingerprint,
		"intended_roles":           []map[string]any{{"role": zkT0Role, "instance": zkT0Instance}},
	}, bearerHeader(token))
	if status != http.StatusCreated {
		t.Fatalf("place the zookeeper role instance = %d (%s)", status, body)
	}
	var host struct {
		HostID string `json:"host_id"`
	}
	if err := json.Unmarshal([]byte(body), &host); err != nil || host.HostID == "" {
		t.Fatalf("decode the placed host %q: %v", body, err)
	}
	return host.HostID
}

func zkT0Drive(t *testing.T, f *fixture, token, hostID, operation, key string) component.RunReport {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodPost, zkT0ComponentPath(hostID, "/operations"), map[string]any{
		"idempotency_key": key,
		"operation":       operation,
	}, bearerHeader(token))
	if status != http.StatusAccepted {
		t.Fatalf("submit %s = %d (%s)", operation, status, body)
	}
	var submitted struct {
		OperationID string `json:"operation_id"`
	}
	if err := json.Unmarshal([]byte(submittedRecord(t, body)), &submitted); err != nil || submitted.OperationID == "" {
		t.Fatalf("decode the submitted %s operation: %v", operation, err)
	}
	status, body = f.do(t, f.client, http.MethodPost,
		zkT0ComponentPath(hostID, "/operations/"+submitted.OperationID+"/execution"), nil, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("run %s = %d (%s)", operation, status, body)
	}
	var report component.RunReport
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatalf("decode the %s report %q: %v", operation, body, err)
	}
	return report
}

func submittedRecord(t *testing.T, body string) string {
	t.Helper()

	var envelope struct {
		Operation json.RawMessage `json:"operation"`
	}
	if err := json.Unmarshal([]byte(body), &envelope); err != nil || len(envelope.Operation) == 0 {
		t.Fatalf("the submission carries no operation record: %q", body)
	}
	return string(envelope.Operation)
}

func zkT0State(t *testing.T, f *fixture, token, hostID string) component.RoleInstanceState {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodGet, zkT0ComponentPath(hostID, "/state"), nil, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("read the role-instance state = %d (%s)", status, body)
	}
	var state component.RoleInstanceState
	if err := json.Unmarshal([]byte(body), &state); err != nil {
		t.Fatalf("decode the role-instance state %q: %v", body, err)
	}
	return state
}

func zkT0Action(t *testing.T, f *fixture, token, hostID, action, key string) (component.RunReport, component.Record) {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodPost, zkT0ComponentPath(hostID, "/operations"), map[string]any{
		"idempotency_key": key,
		"action":          action,
	}, bearerHeader(token))
	if status != http.StatusAccepted {
		t.Fatalf("submit the %s action = %d (%s)", action, status, body)
	}
	var submitted struct {
		OperationID string `json:"operation_id"`
	}
	if err := json.Unmarshal([]byte(submittedRecord(t, body)), &submitted); err != nil || submitted.OperationID == "" {
		t.Fatalf("decode the submitted %s operation: %v", action, err)
	}
	var record component.Record
	if err := json.Unmarshal([]byte(body), &record); err != nil {
		t.Fatalf("decode the submitted action record: %v", err)
	}
	status, body = f.do(t, f.client, http.MethodPost,
		zkT0ComponentPath(hostID, "/operations/"+submitted.OperationID+"/execution"), nil, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("run %s = %d (%s)", action, status, body)
	}
	var report component.RunReport
	if err := json.Unmarshal([]byte(body), &report); err != nil {
		t.Fatalf("decode the %s report %q: %v", action, body, err)
	}
	return report, record
}

func zkT0Command(t *testing.T, f *fixture, token, hostID, operationID, digest string) component.Command {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodGet,
		zkT0ComponentPath(hostID, "/operations/"+operationID+"/command"), nil, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("read the literal command = %d (%s)", status, body)
	}
	var command component.Command
	if err := json.Unmarshal([]byte(body), &command); err != nil {
		t.Fatalf("decode the literal command %q: %v", body, err)
	}
	if command.CommandDigest != digest {
		t.Fatalf("the revealed command digest %q is not the recorded %q", command.CommandDigest, digest)
	}
	return command
}

func (c *zkT0Container) listQuota(t *testing.T, address string) string {
	t.Helper()

	result := c.exec(t, nil, "/usr/sbin/runuser", "-u", "odh-zookeeper", "--", zkT0Payload+"/bin/zkCli.sh", "-server", address+":2181", "listquota", "/zookeeper")
	return result.Stdout + result.Stderr
}

func zkT0Refusal(t *testing.T, mutate func(document map[string]any)) *definition.Refusal {
	t.Helper()

	schemaSource, err := os.ReadFile(t0DefinitionSchema)
	if err != nil {
		t.Fatalf("read the definition schema: %v", err)
	}
	documentSource, err := os.ReadFile(filepath.Join(t0Definitions, t0DefinitionID+".json"))
	if err != nil {
		t.Fatalf("read the shipped definition: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(documentSource, &document); err != nil {
		t.Fatalf("decode the shipped definition: %v", err)
	}
	mutate(document)
	mutated, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode the mutated definition: %v", err)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "definition.schema.json"), schemaSource, 0o644); err != nil {
		t.Fatalf("write the schema: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, t0DefinitionID+".json"), mutated, 0o644); err != nil {
		t.Fatalf("write the mutated definition: %v", err)
	}

	loaded, err := definition.LoadAll(dir, filepath.Join(dir, "definition.schema.json"))
	if err == nil || loaded.Len() != 0 {
		t.Fatalf("the mutated definition directory loaded %d definitions (%v), want it refused whole", loaded.Len(), err)
	}
	var refused *definition.Refusal
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v, want a typed definition refusal", err)
	}
	return refused
}

func zkT0AgentCredentials(t *testing.T) string {
	t.Helper()

	manifest, err := rolemanifest.Load(zkT0RoleManifest, zkT0RoleSchema)
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	emitted, err := privilege.Emit(manifest, privilege.DistributionResolver(t0Pins(t)))
	if err != nil {
		t.Fatalf("emit the shared lists: %v", err)
	}
	list, declared := emitted.List(rolemanifest.Agent)
	if !declared {
		t.Fatalf("the emitted lists carry no agent's list")
	}
	controls, commands, installations := 0, 0, 0
	for _, item := range list.Entries {
		switch {
		case item.Command.RunAs != "":
			if item.Command.RunAs != zkT0RoleAccount || !strings.HasPrefix(item.Command.Command, manifest.Roots.Payload+"/") {
				t.Fatalf("the Agent's list admits %q as %q, want an executable inside a payload bundle run as %s", item.Text(), item.Command.RunAs, zkT0RoleAccount)
			}
			commands++
		case item.Command.Command == entry.SystemctlPath:
			controls++
		case item.Command.Command == entry.InstallPath, item.Command.Command == entry.DnfPath,
			item.Command.Command == entry.GroupaddPath, item.Command.Command == entry.UseraddPath,
			item.Command.Command == entry.TeePath:
			installations++
		default:
			t.Fatalf("the Agent's list admits %q, which is neither unit control, installation nor a component command", item.Text())
		}
	}
	document, err := os.ReadFile(filepath.Join(t0Definitions, t0DefinitionID+".json"))
	if err != nil {
		t.Fatalf("read the shipped definition: %v", err)
	}
	lowered := strings.ToLower(string(document))
	for _, material := range []string{"keytab", "certificate", "passphrase", "kerberos"} {
		if strings.Contains(lowered, material) {
			t.Fatalf("the shipped definition carries a %s, so the Agent would need component credentials", material)
		}
	}
	return "the Agent (" + list.Account + ") holds no ZooKeeper principal, keytab or certificate: its emitted list carries " +
		fmt.Sprint(len(list.Entries)) + " entries, " + fmt.Sprint(controls) + " of them " + entry.SystemctlPath + " on a unit, " +
		fmt.Sprint(commands) + " the ZooKeeper role's own quota readback runs as " + zkT0RoleAccount + " and " +
		fmt.Sprint(installations) + " installation and account creation, and the only component binaries it names are those run-as entries: no entry names a keytab or a certificate, and the shipped definition declares no keytab, certificate, passphrase or Kerberos identity"
}

func runCORE9P(t *testing.T) {
	clearRecord(t, t0CaseCORE9P)

	observed := make([]string, 0, 8)
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		engine := string(db.Engine())
		malformed := zkT0Refusal(t, func(document map[string]any) {
			role := document["roles"].([]any)[0].(map[string]any)
			delete(role["account"].(map[string]any), "creation")
		})
		future := zkT0Refusal(t, func(document map[string]any) {
			document["schema_version"] = 2
		})
		container := startZKT0Container(t)
		container.prepareEnsemble(t)
		container.waitForQuorum(t)

		f := newFixture(t, db, "", withServices(func(t *testing.T, parts fixtureParts) (app.Dependencies, error) {
			registry, err := definition.LoadPinned(t0Definitions, t0DefinitionSchema, t0Pins(t))
			if err != nil {
				return app.Dependencies{}, err
			}
			declaration, declared := registry.Lookup(zookeeper.Identity())
			if !declared {
				return app.Dependencies{}, fmt.Errorf("the shipped definitions carry no zookeeper")
			}
			selected, err := zookeeper.New(declaration, zookeeper.Options{PayloadRoot: zkT0Payload, Root: zkT0Root})
			if err != nil {
				return app.Dependencies{}, err
			}
			adapters, err := adapter.NewRegistry(selected)
			if err != nil {
				return app.Dependencies{}, err
			}
			service, err := component.New(component.Options{
				Inventory:   parts.Inventory,
				Attempts:    parts.Attempts,
				Operations:  parts.Operations,
				Definitions: registry,
				Adapters:    adapters,
				DB:          parts.DB,
				Target: func(context.Context, inventory.Host, string) (adapter.Target, error) {
					return zkT0Target{container: container, actuators: zkT0Actuators(declaration), voters: zkT0TargetVoters(declaration)}, nil
				},
			})
			if err != nil {
				return app.Dependencies{}, err
			}
			return app.Dependencies{Component: service}, nil
		}))
		f.take(t)
		f.bootstrap(t)
		token := f.createToken(t, f.client, f.signIn(t, f.client, t0Actor, t0Password))
		hostID := zkT0PlaceHost(t, f, token)

		installed := zkT0Drive(t, f, token, hostID, "install", "core9p-install-1")
		if installed.State != operation.StateCompleted || len(installed.Steps) != 1 {
			t.Fatalf("the install run = %+v", installed)
		}
		if installed.Steps[0].ObservedState != effect.StateInstalled || !installed.Steps[0].Satisfies {
			t.Fatalf("the install step = %+v", installed.Steps[0])
		}
		again := zkT0Drive(t, f, token, hostID, "install", "core9p-install-2")
		if again.State != operation.StateCompleted || again.Steps[0].ObservedState != effect.StateUnchanged || !again.Steps[0].Satisfies {
			t.Fatalf("the second install = %+v", again)
		}

		serving := zkT0Drive(t, f, token, hostID, "observe", "core9p-observe-1")
		if serving.State != operation.StateCompleted || serving.Steps[0].ObservedState != effect.StateServing || !serving.Steps[0].Satisfies {
			t.Fatalf("the observe run = %+v", serving)
		}

		action, recorded := zkT0Action(t, f, token, hostID, "zookeeper-setquota", "core9p-action-1")
		if action.State != operation.StateCompleted || len(action.Steps) != 1 {
			t.Fatalf("the action run = %+v", action)
		}
		step := action.Steps[0]
		if step.ActuatorUnit != "odh-zookeeper-actuator-zookeeper-setquota@zk1.service" || step.ActuatorState != effect.StateActive {
			t.Fatalf("the actuator step = %+v, want the literal unit and its own result", step)
		}
		if step.ObservedState != effect.StateActive || !step.Satisfies || len(step.CommandDigest) != 64 {
			t.Fatalf("the ensemble's answer = %+v, want the quota observed behind a digest", step)
		}
		if recorded.Action == nil || len(recorded.Action.CommandDigest) != 64 || recorded.Action.Unit != step.ActuatorUnit {
			t.Fatalf("the operation record carries %+v, want the action behind its digest", recorded.Action)
		}
		if recorded.Action.CommandDigest == step.CommandDigest {
			t.Fatalf("the definition's digest and the digest of the command the actuator ran are the same value")
		}
		command := zkT0Command(t, f, token, hostID, recorded.Operation.ID, recorded.Action.CommandDigest)
		if command.ExecStart != "{payload}/bin/zkCli.sh -server 127.0.0.1:2181 setquota -n 1000 /zookeeper" {
			t.Fatalf("the revealed literal command = %q", command.ExecStart)
		}
		quota := container.listQuota(t, "127.0.0.1")
		if !strings.Contains(quota, "count=1000") {
			t.Fatalf("the ensemble does not report the quota the actuator set: %s", quota)
		}
		if !strings.Contains(quota, "Output stat for /zookeeper") {
			t.Fatalf("listquota returned no ensemble answer: %s", quota)
		}

		drained := zkT0Drive(t, f, token, hostID, "drain", "core9p-drain-1")
		if drained.State != operation.StateCompleted || drained.Steps[0].ObservedState != effect.StateDrained || !drained.Steps[0].Satisfies {
			t.Fatalf("the drain run = %+v", drained)
		}

		state := zkT0State(t, f, token, hostID)
		if state.State != component.StateMaintenance || state.ObservedState != effect.StateDrained {
			t.Fatalf("the recorded role-instance state = %+v, want maintenance", state)
		}
		if state.EvidenceDigest != drained.Steps[0].EvidenceDigest {
			t.Fatalf("the state digest %q is not the drain observation %q", state.EvidenceDigest, drained.Steps[0].EvidenceDigest)
		}
		if container.serving(t, "127.0.0.1") {
			t.Fatalf("zk1 still answers srvr after the drain reported drained")
		}
		if !container.serving(t, "127.0.0.2") || !container.serving(t, "127.0.0.3") {
			t.Fatalf("the two remaining voters no longer answer srvr, so the quorum was lost")
		}

		observed = append(observed,
			engine+": a document whose account carried no creation value was refused at load with code "+malformed.Code+" naming the definition "+malformed.Definition+" and the field "+malformed.Field+", and the directory loaded no definition at all",
			engine+": a document carrying schema_version 2 was refused before any field was parsed, naming the required major "+future.Params[definition.ParamRequired]+" and the present major "+future.Params[definition.ParamPresent],
			engine+": the inventory API placed "+zkT0Role+"/"+zkT0Instance+" on the container host and the component API installed it, reporting "+effect.StateInstalled+" and then "+effect.StateUnchanged+" on a second run",
			engine+": the action route submitted zookeeper-setquota, which the record shows behind digest "+recorded.Action.CommandDigest+" on the literal unit "+step.ActuatorUnit+", and the authorized command route revealed "+command.ExecStart,
			engine+": the container ran the adapter's literal readback argv, which the Agent's list carries as an entry run as "+zkT0RoleAccount+", and listquota /zookeeper then answered count=1000, so the recorded "+step.ObservedState+" is the ensemble's own answer and not the actuator's exit code",
			engine+": the observe route reported "+effect.StateServing+" with evidence digest "+serving.Steps[0].EvidenceDigest+" only while the voter answered srvr on the client protocol",
			engine+": the drain route stopped the voter, reported "+effect.StateDrained+" and the state route then read "+state.State+" with that observation's digest",
			engine+": after the drain zk1 no longer answered srvr while zk2 and zk3 still did, so the two remaining voters kept the quorum",
			engine+": "+zkT0AgentCredentials(t),
			engine+": the docker-exec target stands in for the verified SSH route; the container has no systemd, so the target answered the drain's unit control with a stand-in that ran the payload's own zkServer.sh, and the production target that dials the verified route is exercised by internal/component's own test and not from here",
		)
	})

	writeRecord(t, t0Record{
		started:            time.Now().UTC(),
		Case:               t0CaseCORE9P,
		Tier:               "T0",
		Substrate:          "a rockylinux:9 container running Apache ZooKeeper 3.10.0 as a three-server loopback ensemble, driven by the Manager's in-process T0 fixture over its authenticated API on one management database process per engine, with a docker-exec target bound in place of the verified SSH route; container behaviour is not the admitted operating system's behaviour",
		FaultClass:         faultNone,
		Engines:            "postgres, mysql",
		AgentCredentials:   zkT0AgentCredentials(t),
		WhatItProves:       "In the Manager's in-process T0 fixture on both management engines a document whose account carried no creation value is refused whole at load while naming the definition and the field, and a document at an unimplemented major is refused before any field is parsed while naming the required and the present major; through the authenticated Manager API on both management engines the shipped zookeeper definition and adapter placed the zookeeper-voter/zk1 role instance on a container host, installed the component (installed, then unchanged on a second run), observed it as serving only while it answered the client protocol, ran the zookeeper-setquota native action as odh-zookeeper through the literal actuator unit's ExecStart and recorded the ensemble's own listquota answer as the outcome, with the literal command behind a digest the operation record carries and an authorized route reveals, drained the instance after requiring the remaining voters to keep a quorum, reported drained only once the stopped instance no longer answered, and recorded the role-instance state as maintenance rather than failed while the two remaining voters kept the quorum.",
		WhatItDoesNotProve: "Container behaviour is not the admitted operating system's behaviour: the container has no systemd and no sudoers, so the docker-exec target ran the adapter's literal argv as root rather than starting the actuator unit under systemd and running the readback through the entry's odh-zookeeper run-as, and the Agent that would run both was admitted by the privilege derivation and the emitted list only, never by a live sudo; the drain likewise issued the declared unit's own control into a target that stood in for systemd and ran the payload's zkServer.sh as root rather than the unit through the Agent; the docker-exec target stands in for the verified SSH route, so this run dials no host over SSH, and the production target that would refuse a command its manager's list does not admit is exercised by the component's own test rather than from here. No verified SSH route, offline-repository package installation, account creation, systemd unit, live agent systemctl call, T1 guest or evidence-ledger row is exercised.",
		RecordedAt:         time.Now().UTC(),
		Commit:             currentCommit(t),
		Run:                "go test -count=1 -run TestT0SelfChecks/CORE-9P ./tests/t0",
		Observed:           observed,
	})
}

func t0Pins(t *testing.T) distribution.Manifest {
	t.Helper()

	pinned, err := distribution.Load(t0Distribution, t0DistributionSchema)
	if err != nil {
		t.Fatalf("load the pinned distribution: %v", err)
	}
	return pinned
}
