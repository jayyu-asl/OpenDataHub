package zookeeper_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/zookeeper"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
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
	ensembleMajority      = 2
	startupBudget         = 90 * time.Second
	configurationRelative = "/etc/zookeeper/zookeeper-voter/conf"
)

type container struct {
	name string
}

type containerTarget struct {
	container string
	commands  []string
}

func (t *containerTarget) Run(ctx context.Context, argv []string, stdin []byte) (adapter.Result, error) {
	t.commands = append(t.commands, strings.Join(argv, " "))
	arguments := append([]string{"exec", "-i", t.container}, argv...)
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
RUN curl -fsSL https://archive.apache.org/dist/zookeeper/zookeeper-3.9.2/apache-zookeeper-3.9.2-bin.tar.gz -o /tmp/zookeeper.tar.gz \
 && tar -xzf /tmp/zookeeper.tar.gz -C /opt \
 && mv /opt/apache-zookeeper-3.9.2-bin /opt/zookeeper \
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

func TestRealZooKeeperIsInstalledObservedAndDrainedOnAThreeServerEnsemble(t *testing.T) {
	c := startContainer(t)
	prepareEnsemble(t, c)
	a := newAdapter(t)
	target := &containerTarget{container: c.name}

	installed, err := a.Install(context.Background(), request(adapter.OperationInstall, "zk1", nil), target)
	if err != nil {
		t.Fatalf("the first install refused: %v", err)
	}
	if installed.ObservedState != effect.StateInstalled || !installed.Satisfies {
		t.Fatalf("first install = %+v, want the installed state", installed)
	}
	again, err := a.Install(context.Background(), request(adapter.OperationInstall, "zk1", nil), target)
	if err != nil {
		t.Fatalf("the second install refused: %v", err)
	}
	if again.ObservedState != effect.StateUnchanged || !again.Satisfies || again.EvidenceDigest == "" {
		t.Fatalf("second install = %+v, want the unchanged state and its evidence", again)
	}

	stopped, err := a.Observe(context.Background(), request(adapter.OperationObserve, "zk1", nil), target)
	if err != nil {
		t.Fatalf("the observation of a stopped server refused: %v", err)
	}
	if stopped.ObservedState != effect.StateStopped || stopped.Satisfies {
		t.Fatalf("stopped observation = %+v, want unhealthy", stopped)
	}

	for _, index := range []string{"1", "2", "3"} {
		c.start(t, index)
	}
	waitForServing(t, a, target)

	serving, err := a.Observe(context.Background(), request(adapter.OperationObserve, "zk1", nil), target)
	if err != nil {
		t.Fatalf("the observation of a serving voter refused: %v", err)
	}
	if serving.ObservedState != effect.StateServing || !serving.Satisfies {
		t.Fatalf("serving observation = %+v, want healthy", serving)
	}

	target.commands = nil
	drained, err := a.Drain(context.Background(), request(adapter.OperationDrain, "zk1", nil), target)
	if err != nil {
		t.Fatalf("the drain refused: %v", err)
	}
	if drained.ObservedState != effect.StateDrained || !drained.Satisfies {
		t.Fatalf("drain = %+v, want drained", drained)
	}

	if answers(t, c, "127.0.0.1") {
		t.Fatalf("zk1 still admits work after the drain reported drained")
	}
	answering := 0
	for _, address := range []string{"127.0.0.2", "127.0.0.3"} {
		if answers(t, c, address) {
			answering++
		}
	}
	if answering < ensembleMajority-1 {
		t.Fatalf("the remaining ensemble answers on %d of 2 voters, so the quorum was lost", answering)
	}
	if !stoppedBeforeDrained(t, target.commands) {
		t.Fatalf("the drain probed the stopped server before it issued the stop:\n%s", strings.Join(target.commands, "\n"))
	}
}

func waitForServing(t *testing.T, a *zookeeper.Adapter, target adapter.Target) {
	t.Helper()

	deadline := time.Now().Add(startupBudget)
	for time.Now().Before(deadline) {
		reading, err := a.Observe(context.Background(), request(adapter.OperationObserve, "zk1", nil), target)
		if err == nil && reading.ObservedState == effect.StateServing {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("the three-server ensemble did not report a serving voter within %s", startupBudget)
}

func answers(t *testing.T, c *container, address string) bool {
	t.Helper()

	result, err := run(context.Background(), []byte("srvr"), "exec", "-i", c.name, "nc", "-w", "3", address, "2181")
	if err != nil {
		t.Fatalf("probe %s: %v", address, err)
	}
	return result.ExitCode == 0 && strings.Contains(result.Stdout, "Mode:")
}

func stoppedBeforeDrained(t *testing.T, commands []string) bool {
	t.Helper()

	stop, probe := -1, -1
	for index, command := range commands {
		if strings.Contains(command, "zkServer.sh") && strings.HasSuffix(command, "stop") {
			stop = index
			continue
		}
		if strings.HasPrefix(command, "nc ") && strings.Contains(command, "127.0.0.1") {
			probe = index
		}
	}
	return stop >= 0 && probe > stop
}

func TestTheNativeActionRunsAsTheZooKeeperAccountAndTheEnsembleReportsTheQuota(t *testing.T) {
	c := startContainer(t)
	prepareEnsemble(t, c)
	c.start(t, "1")
	c.start(t, "2")
	c.start(t, "3")
	a := newAdapter(t)
	target := &containerTarget{container: c.name}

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
	if !strings.Contains(strings.Join(target.commands, "\n"), "runuser -u odh-zookeeper -- "+payloadRoot+"/bin/zkCli.sh -server 127.0.0.1:2181 setquota -n 1000 /") {
		t.Fatalf("the literal command did not run as odh-zookeeper: %v", target.commands)
	}

	c.write(t, instanceRoot+"/zk1"+configurationRelative+"/zoo.cfg", strings.Replace(zooConfiguration("1"), "clientPort=2181", "clientPort=2182", 1))
	ran := len(target.commands)
	_, refused := a.Action(context.Background(), action, target)
	var typed *adapter.Refusal
	if !errors.As(refused, &typed) || typed.Code != zookeeper.CodeActionPortNotLiteral {
		t.Fatalf("a rendered clientPort other than 2181 = %v, want %s", refused, zookeeper.CodeActionPortNotLiteral)
	}
	for _, command := range target.commands[ran:] {
		if strings.Contains(command, "zkCli.sh") {
			t.Fatalf("the refused action still ran %q, want nothing before the actuator starts", command)
		}
	}
}

func TestTheAgentIdentityHoldsNoZooKeeperPrincipalKeytabOrCertificate(t *testing.T) {
	manifest, err := rolemanifest.Load("../../../contracts/roles/starter-set.json", "../../../contracts/roles/role-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the role manifest: %v", err)
	}
	if agent := manifest.Principals[privilege.PrincipalB]; agent.Account != "odh-agent" {
		t.Fatalf("principal B = %+v, want the agent account", agent)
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
	if !admitted || control.Principal != privilege.PrincipalB || control.Account != "odh-agent" {
		t.Fatalf("the actuator control = %+v, want principal B starting the unit and nothing else", control)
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
