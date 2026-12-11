package zookeeper_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/zookeeper"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	zookeeperImage        = "odh-zookeeper-gate:1"
	definitionDirectory   = "../../../contracts/definitions"
	definitionSchema      = "../../../contracts/definitions/definition.schema.json"
	containerRun          = "docker"
	buildNetwork          = "host"
	payloadRoot           = "/opt/zookeeper"
	instanceRoot          = "/srv"
	configurationRelative = "/etc/zookeeper/zookeeper-voter/conf"
	zookeeperAccount      = "odh-zookeeper"
	startVerb             = "start"
)

type container struct {
	name string
}

type containerTarget struct {
	container string
	commands  []string
	unitRuns  []string
	accounts  map[string]string
	actuators map[string][]string
}

func componentAccounts(t *testing.T) map[string]string {
	t.Helper()

	manifest, err := rolemanifest.Load("../../../contracts/roles/starter-set.json", "../../../contracts/roles/role-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	commands, err := privilege.DeclaredCommands(manifest)
	if err != nil {
		t.Fatalf("derive the component commands the role manifest declares: %v", err)
	}
	accounts := map[string]string{}
	for _, command := range commands {
		if command.Artifact != zookeeper.Artifact {
			continue
		}
		accounts[path.Base(command.Executable)+" "+strings.Join(command.Arguments, " ")] = command.RunAs
	}
	return accounts
}

func actuatorCommands(t *testing.T) map[string][]string {
	t.Helper()

	manifest, err := rolemanifest.Load("../../../contracts/roles/starter-set.json", "../../../contracts/roles/role-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	commands := map[string][]string{}
	for _, action := range manifest.NativeActions {
		if action.Artifact != zookeeper.Artifact {
			continue
		}
		for _, instance := range action.Instances {
			argv := []string{payloadRoot + "/" + action.Executable}
			commands[action.ActuatorUnitName(instance)] = append(argv, action.ArgumentsFor(instance)...)
		}
	}
	return commands
}

func (t *containerTarget) Run(ctx context.Context, argv []string, stdin []byte) (adapter.Result, error) {
	t.commands = append(t.commands, strings.Join(argv, " "))
	if len(argv) == 3 && argv[0] == entry.SystemctlPath && argv[1] == startVerb {
		if unit, declared := t.actuators[argv[2]]; declared {
			t.unitRuns = append(t.unitRuns, strings.Join(unit, " "))
			issued := append([]string{"/usr/sbin/runuser", "-u", zookeeperAccount, "--"}, unit...)
			return run(ctx, stdin, append([]string{"exec", "-i", t.container}, issued...)...)
		}
	}
	issued := argv
	if account, declared := t.accounts[path.Base(argv[0])+" "+strings.Join(argv[1:], " ")]; declared {
		issued = append([]string{"/usr/sbin/runuser", "-u", account, "--"}, argv...)
	}
	arguments := append([]string{"exec", "-i", t.container}, issued...)
	return run(ctx, stdin, arguments...)
}

func run(ctx context.Context, stdin []byte, arguments ...string) (adapter.Result, error) {
	path, err := exec.LookPath(containerRun)
	if err != nil {
		return adapter.Result{}, err
	}
	command := exec.CommandContext(ctx, path, arguments...)
	if len(stdin) > 0 {
		command.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	err = command.Run()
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

func declaration(t *testing.T) definition.Definition {
	t.Helper()

	registry, err := definition.LoadAll(definitionDirectory, definitionSchema)
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	found, declared := registry.Lookup(zookeeper.Identity())
	if !declared {
		t.Fatalf("the shipped definitions carry no zookeeper at major 1")
	}
	return found
}

func startContainer(t *testing.T) *container {
	t.Helper()

	build := filepath.Join(t.TempDir(), "Dockerfile")
	body := `FROM rockylinux:9
RUN dnf install -y -q java-17-openjdk-headless nmap-ncat tar gzip && dnf clean all
RUN curl -fsSL https://archive.apache.org/dist/zookeeper/zookeeper-3.10.0/apache-zookeeper-3.10.0-bin.tar.gz -o /tmp/zookeeper.tar.gz \
 && tar -xzf /tmp/zookeeper.tar.gz -C /opt \
 && mv /opt/apache-zookeeper-3.10.0-bin /opt/zookeeper \
 && rm -f /tmp/zookeeper.tar.gz
RUN groupadd -r odh-zookeeper && useradd -r -g odh-zookeeper -M -s /sbin/nologin odh-zookeeper
`
	if err := os.WriteFile(build, []byte(body), 0o644); err != nil {
		t.Fatalf("write the container build context: %v", err)
	}
	if output, err := run(context.Background(), nil, "build", "--network", buildNetwork, "-t", zookeeperImage, filepath.Dir(build)); err != nil || output.ExitCode != 0 {
		t.Fatalf("the ZooKeeper gate could not build its container image: %v\n%+v", err, output)
	}

	name := fmt.Sprintf("odh-zookeeper-gate-%d", time.Now().UnixNano())
	if output, err := run(context.Background(), nil, "run", "--rm", "-d", "--network", "host", "--name", name, zookeeperImage, "sleep", "infinity"); err != nil || output.ExitCode != 0 {
		t.Fatalf("the ZooKeeper gate could not start its container: %v\n%+v", err, output)
	}
	t.Cleanup(func() {
		_, _ = run(context.Background(), nil, "rm", "-f", name)
	})
	return &container{name: name}
}

func (c *container) exec(t *testing.T, stdin []byte, arguments ...string) adapter.Result {
	t.Helper()

	result, err := run(context.Background(), stdin, append([]string{"exec", "-i", c.name}, arguments...)...)
	if err != nil {
		t.Fatalf("docker exec %v: %v", arguments, err)
	}
	if result.ExitCode != 0 {
		t.Fatalf("docker exec %v = %d\n%s%s", arguments, result.ExitCode, result.Stdout, result.Stderr)
	}
	return result
}

func (c *container) write(t *testing.T, path, content string) {
	t.Helper()

	c.exec(t, []byte(content), "sh", "-c", "cat > "+path)
}

func zooConfiguration(index string) string {
	return fmt.Sprintf(`tickTime=2000
initLimit=10
syncLimit=5
admin.enableServer=false
dataDir=/srv/zk%s/var/lib/zookeeper
clientPort=2181
clientPortAddress=127.0.0.%s
server.1=127.0.0.1:2888:3888
server.2=127.0.0.2:2888:3888
server.3=127.0.0.3:2888:3888
`, index, index)
}

func prepareEnsemble(t *testing.T, c *container) {
	t.Helper()

	for _, index := range []string{"1", "2", "3"} {
		root := instanceRoot + "/zk" + index
		c.exec(t, nil, "install", "-d", "-m", "0755", "-o", "root", "-g", "root", root+configurationRelative)
		c.exec(t, nil, "install", "-d", "-m", "0755", "-o", "odh-zookeeper", "-g", "odh-zookeeper", root+"/var/lib/zookeeper")
		c.write(t, root+configurationRelative+"/zoo.cfg", zooConfiguration(index))
		c.write(t, root+"/var/lib/zookeeper/myid", index+"\n")
	}
}

func (c *container) start(t *testing.T, index string) {
	t.Helper()

	if _, err := run(context.Background(), nil, "exec", "-i", c.name, payloadRoot+"/bin/zkServer.sh", "--config", instanceRoot+"/zk"+index+configurationRelative, "start"); err != nil {
		t.Fatalf("start the voter zk%s: %v", index, err)
	}
}

func request(operation adapter.Operation, instance string, desired map[string]string) adapter.Request {
	return adapter.Request{
		Definition: zookeeper.Identity(),
		Service:    zookeeper.ID,
		Role:       zookeeper.Role,
		Instance:   instance,
		Operation:  operation,
		Desired:    desired,
	}
}

func newAdapter(t *testing.T) *zookeeper.Adapter {
	t.Helper()

	created, err := zookeeper.New(declaration(t), zookeeper.Options{PayloadRoot: payloadRoot, Root: instanceRoot})
	if err != nil {
		t.Fatalf("build the zookeeper adapter: %v", err)
	}
	return created
}

func TestTheNativeActionRunsAsTheZooKeeperAccountAndTheEnsembleReportsTheQuota(t *testing.T) {
	c := startContainer(t)
	prepareEnsemble(t, c)
	c.start(t, "1")
	c.start(t, "2")
	c.start(t, "3")
	a := newAdapter(t)
	target := &containerTarget{container: c.name, accounts: componentAccounts(t), actuators: actuatorCommands(t)}

	action := adapter.ActionRequest{
		Request: request(adapter.OperationObserve, "zk1", nil),
		Action:  "zookeeper-setquota",
	}
	before := c.exec(t, nil, "/usr/sbin/runuser", "-u", "odh-zookeeper", "--", payloadRoot+"/bin/zkCli.sh", "-server", "127.0.0.1:2181", "listquota", "/zookeeper")
	if !strings.Contains(before.Stdout+before.Stderr, "does not exist") && !strings.Contains(before.Stdout+before.Stderr, "count=-1") {
		t.Fatalf("a quota was already set before the action: %s%s", before.Stdout, before.Stderr)
	}

	reading, err := a.Action(context.Background(), action, target)
	if err != nil {
		t.Fatalf("the native action refused: %v", err)
	}
	if reading.ObservedState != effect.StateActive || !reading.Satisfies {
		t.Fatalf("the ensemble's answer = %+v, want the quota observed", reading)
	}
	if reading.ActuatorState != effect.StateActive {
		t.Fatalf("the actuator state = %q, want the unit's own result recorded", reading.ActuatorState)
	}
	if len(reading.CommandDigest) != 64 {
		t.Fatalf("the command digest = %q, want a sha256 hex digest", reading.CommandDigest)
	}

	answer := c.exec(t, nil, "/usr/sbin/runuser", "-u", "odh-zookeeper", "--", payloadRoot+"/bin/zkCli.sh", "-server", "127.0.0.1:2181", "listquota", "/zookeeper")
	if !strings.Contains(answer.Stdout+answer.Stderr, "count=1000") {
		t.Fatalf("listquota does not show the quota the actuator set: %s%s", answer.Stdout, answer.Stderr)
	}
	issued := strings.Join(target.commands, "\n")
	for _, line := range []string{
		entry.SystemctlPath + " " + startVerb + " odh-zookeeper-actuator-zookeeper-setquota@zk1.service",
		payloadRoot + "/bin/zkCli.sh -server 127.0.0.1:2181 listquota /zookeeper",
	} {
		if !strings.Contains(issued, line) {
			t.Fatalf("the adapter did not issue the literal command %q: %v", line, target.commands)
		}
	}
	if ran := strings.Join(target.unitRuns, "\n"); !strings.Contains(ran, payloadRoot+"/bin/zkCli.sh -server 127.0.0.1:2181 setquota -n 1000 /zookeeper") {
		t.Fatalf("the actuator unit did not run its declared command: %v", target.unitRuns)
	}
	for _, named := range []string{"runuser", "-u "} {
		if strings.Contains(issued, named) {
			t.Fatalf("the adapter named %q in a command, which the entry carries instead: %v", named, target.commands)
		}
	}
	for _, command := range target.commands {
		for _, field := range strings.Fields(command) {
			if field == zookeeperAccount {
				t.Fatalf("the adapter named the account %q as a run-as in %q, which the entry carries instead", zookeeperAccount, command)
			}
		}
	}
	if account := target.accounts["zkCli.sh -server 127.0.0.1:2181 listquota /zookeeper"]; account != zookeeperAccount {
		t.Fatalf("the readback entry runs as %q, want the ZooKeeper role account", account)
	}
	if reading.Stdout == nil || !strings.Contains(string(reading.Stdout), "count=1000") {
		t.Fatalf("the action's answer = %q, want the ensemble's own listquota answer", reading.Stdout)
	}

	c.write(t, instanceRoot+"/zk1"+configurationRelative+"/zoo.cfg", strings.Replace(zooConfiguration("1"), "clientPort=2181", "clientPort=2182", 1))
	ran := len(target.commands)
	_, refused := a.Action(context.Background(), action, target)
	var typed *adapter.Refusal
	if !errors.As(refused, &typed) || typed.Code != zookeeper.CodeActionPortNotLiteral {
		t.Fatalf("a rendered clientPort other than 2181 = %v, want %s", refused, zookeeper.CodeActionPortNotLiteral)
	}
	for _, command := range target.commands[ran:] {
		if strings.Contains(command, "zkCli.sh") || strings.Contains(command, entry.SystemctlPath) {
			t.Fatalf("the refused action still ran %q, want nothing before the actuator starts", command)
		}
	}
}

func TestTheAgentIdentityHoldsNoZooKeeperPrincipalKeytabOrCertificate(t *testing.T) {
	manifest, err := rolemanifest.Load("../../../contracts/roles/starter-set.json", "../../../contracts/roles/role-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	if agent := manifest.Accounts[rolemanifest.Agent]; agent.Name != "odh-agent" {
		t.Fatalf("the agent's account = %+v, want odh-agent", agent)
	}
	action, declared := manifest.NativeAction("zookeeper-setquota")
	if !declared || action.Account != "odh-zookeeper" {
		t.Fatalf("the native action = %+v, want the ZooKeeper role account", action)
	}
	for _, declared := range manifest.NativeActions {
		if declared.Family == zookeeper.ID && declared.Account != "odh-zookeeper" {
			t.Fatalf("the action %s runs as %s, want the ZooKeeper account", declared.ID, declared.Account)
		}
	}
	control, admitted := privilege.Admit(manifest).ActuatorControl("start", action.ActuatorUnitName("zk1"))
	if !admitted || control.Account != "odh-agent" {
		t.Fatalf("the actuator control = %+v, want the agent's account starting the unit and nothing else", control)
	}

	source, err := os.ReadFile("../../../contracts/roles/starter-set.json")
	if err != nil {
		t.Fatalf("read the role manifest: %v", err)
	}
	for _, line := range strings.Split(string(source), "\n") {
		if !strings.Contains(line, zookeeper.ID) {
			continue
		}
		for _, material := range []string{"keytab", "certificate", ".pem", ".crt", ".key"} {
			if strings.Contains(strings.ToLower(line), material) {
				t.Fatalf("the manifest line %q carries ZooKeeper material %q", strings.TrimSpace(line), material)
			}
		}
	}
}
