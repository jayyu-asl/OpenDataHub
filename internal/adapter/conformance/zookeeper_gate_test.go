package conformance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/zookeeper"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
)

const (
	zookeeperImage     = "odh-zookeeper-gate:1"
	zookeeperEngine    = "docker"
	zookeeperPayload   = "/opt/zookeeper"
	zookeeperRoot      = "/srv"
	zookeeperPort      = "22181"
	zookeeperServer    = "22888:23888"
	zookeeperAddress   = "127.0.0.1"
	zookeeperBudget    = 90 * time.Second
	zookeeperPoll      = 500 * time.Millisecond
	zookeeperClientKey = "clientPort"
	zookeeperPidFile   = "/var/lib/zookeeper/zookeeper_server.pid"
	zookeeperStopVerb  = "stop"
	zookeeperSystemctl = entry.SystemctlPath
	zookeeperImageDef  = `FROM rockylinux:9
RUN dnf install -y -q java-17-openjdk-headless nmap-ncat tar gzip && dnf clean all
RUN curl -fsSL https://archive.apache.org/dist/zookeeper/zookeeper-3.10.0/apache-zookeeper-3.10.0-bin.tar.gz -o /tmp/zookeeper.tar.gz \
 && tar -xzf /tmp/zookeeper.tar.gz -C /opt \
 && mv /opt/apache-zookeeper-3.10.0-bin /opt/zookeeper \
 && rm -f /tmp/zookeeper.tar.gz
RUN groupadd -r odh-zookeeper && useradd -r -g odh-zookeeper -M -s /sbin/nologin odh-zookeeper
`
)

var zookeeperIdentity = zookeeper.Identity()

type zookeeperPoint struct {
	container   *container
	declaration definition.Definition
	adapter     *zookeeper.Adapter
}

func newZookeeperPoint(t *testing.T, shipped definition.Registry) *zookeeperPoint {
	t.Helper()

	declaration, declared := shipped.Lookup(zookeeperIdentity)
	if !declared {
		t.Fatalf("the shipped definitions carry no %s", zookeeperIdentity)
	}
	selected, err := zookeeper.New(declaration, zookeeper.Options{PayloadRoot: zookeeperPayload, Root: zookeeperRoot})
	if err != nil {
		t.Fatalf("build the ZooKeeper adapter: %v", err)
	}
	return &zookeeperPoint{container: startZooKeeperContainer(t), declaration: declaration, adapter: selected}
}

func (p *zookeeperPoint) Substrate() string {
	return SubstrateContainer
}

func (p *zookeeperPoint) Run(ctx context.Context, argv []string, stdin []byte) (adapter.Result, error) {
	if len(argv) == 3 && argv[0] == zookeeperSystemctl && argv[1] == zookeeperStopVerb {
		return p.stopUnit(ctx, argv[2])
	}
	return p.container.run(ctx, stdin, append([]string{"exec", "-i", p.container.name}, argv...)...)
}

func (p *zookeeperPoint) stopUnit(ctx context.Context, unit string) (adapter.Result, error) {
	index, declared := p.voterIndex(unit)
	if !declared {
		return adapter.Result{ExitCode: 5, Stderr: "Unit " + unit + " not found."}, nil
	}
	pid, err := p.container.run(ctx, nil, "exec", "-i", p.container.name, "cat", voterRoot(index)+zookeeperPidFile)
	if err != nil {
		return adapter.Result{}, err
	}
	if pid.ExitCode != 0 || strings.TrimSpace(pid.Stdout) == "" {
		return adapter.Result{ExitCode: 5, Stderr: "Unit " + unit + " is not running."}, nil
	}
	return p.container.run(ctx, nil, "exec", "-i", p.container.name, "kill", "-TERM", strings.TrimSpace(pid.Stdout))
}

func (p *zookeeperPoint) voterIndex(unit string) (string, bool) {
	for _, role := range p.declaration.Roles {
		for _, instance := range role.Instances.Values {
			if effect.RoleUnitName(role.Role, instance) == unit {
				return voterIndex(role, instance), true
			}
		}
	}
	return "", false
}

func (p *zookeeperPoint) Desired(role, instance string, variant int) map[string]string {
	declared, found := p.declaration.Role(role)
	if !found {
		return nil
	}
	index := voterIndex(declared, instance)
	tick := map[int]string{0: "2000", 1: "3000"}[variant]
	desired := map[string]string{
		zookeeperClientKey:  zookeeperPort,
		"clientPortAddress": zookeeperAddress + index,
		"tickTime":          tick,
		"initLimit":         "10",
		"syncLimit":         "5",
		"dataDir":           voterRoot(index) + "/var/lib/zookeeper",
	}
	for position, value := range declared.Instances.Values {
		desired[fmt.Sprintf("server.%d", position+1)] = zookeeperAddress + voterIndex(declared, value) + ":" + zookeeperServer
	}
	return desired
}

func (p *zookeeperPoint) Start(ctx context.Context, declaration definition.Definition, role definition.Role, instance string) error {
	for _, voter := range role.Instances.Values {
		index := voterIndex(role, voter)
		root := voterRoot(index)
		configuration := root + role.Configuration.Files[0].Path
		if err := p.container.must(ctx, nil, "install", "-d", "-m", "0755", "-o", "root", "-g", "root", filepath.Dir(configuration)); err != nil {
			return err
		}
		if voter != instance {
			if err := p.container.must(ctx, []byte(renderedConfiguration(p.Desired(role.Role, voter, 0))), "sh", "-c", "cat > "+configuration); err != nil {
				return err
			}
		}
		if err := p.container.must(ctx, nil, "install", "-d", "-m", "0755", "-o", "odh-zookeeper", "-g", "odh-zookeeper", root+"/var/lib/zookeeper"); err != nil {
			return err
		}
		if err := p.container.must(ctx, []byte(index+"\n"), "sh", "-c", "cat > "+root+"/var/lib/zookeeper/myid"); err != nil {
			return err
		}
	}
	executable := strings.Fields(strings.ReplaceAll(role.Units[0].ExecStart, payloadPlaceholder, zookeeperPayload))[0]
	for _, voter := range role.Instances.Values {
		index := voterIndex(role, voter)
		argv := []string{executable, "--config", filepath.Dir(voterRoot(index) + role.Configuration.Files[0].Path), "start"}
		if _, err := p.Run(ctx, argv, nil); err != nil {
			return err
		}
	}
	return p.awaitServing(ctx, role, instance)
}

func (p *zookeeperPoint) awaitServing(ctx context.Context, role definition.Role, instance string) error {
	index := voterIndex(role, instance)
	deadline := time.Now().Add(zookeeperBudget)
	for {
		result, err := p.Run(ctx, []string{"nc", "-w", "3", zookeeperAddress + index, zookeeperPort}, []byte("srvr"))
		if err == nil && result.ExitCode == 0 && strings.Contains(result.Stdout, "Mode:") {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the ensemble did not report a serving voter %s within %s: %+v %v", instance, zookeeperBudget, result, err)
		}
		time.Sleep(zookeeperPoll)
	}
}

func voterRoot(index string) string {
	return zookeeperRoot + "/zk" + index
}

func voterIndex(role definition.Role, instance string) string {
	for position, declared := range role.Instances.Values {
		if declared == instance {
			return fmt.Sprint(position + 1)
		}
	}
	return ""
}

func renderedConfiguration(desired map[string]string) string {
	keys := make([]string, 0, len(desired))
	for key := range desired {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, key := range keys {
		lines = append(lines, key+"="+desired[key])
	}
	return strings.Join(lines, "\n") + "\n"
}

type container struct {
	name string
}

func startZooKeeperContainer(t *testing.T) *container {
	t.Helper()

	if _, err := exec.LookPath(zookeeperEngine); err != nil {
		t.Fatalf("the ZooKeeper gate needs %s on PATH to run against a real component: %v", zookeeperEngine, err)
	}
	build := filepath.Join(t.TempDir(), "Dockerfile")
	if err := os.WriteFile(build, []byte(zookeeperImageDef), 0o644); err != nil {
		t.Fatalf("write the container build context: %v", err)
	}
	if output, err := engineRun(context.Background(), nil, "build", "--network", "host", "-t", zookeeperImage, filepath.Dir(build)); err != nil || output.ExitCode != 0 {
		t.Fatalf("the ZooKeeper gate could not build its container image: %v\n%+v", err, output)
	}

	name := fmt.Sprintf("odh-zookeeper-conformance-%d", time.Now().UnixNano())
	if output, err := engineRun(context.Background(), nil, "run", "--rm", "-d", "--network", "host", "--name", name, zookeeperImage, "sleep", "infinity"); err != nil || output.ExitCode != 0 {
		t.Fatalf("the ZooKeeper gate could not start its container: %v\n%+v", err, output)
	}
	t.Cleanup(func() {
		_, _ = engineRun(context.Background(), nil, "rm", "-f", name)
	})
	return &container{name: name}
}

func (c *container) run(ctx context.Context, stdin []byte, arguments ...string) (adapter.Result, error) {
	return engineRun(ctx, stdin, arguments...)
}

func (c *container) must(ctx context.Context, stdin []byte, arguments ...string) error {
	result, err := c.run(ctx, stdin, append([]string{"exec", "-i", c.name}, arguments...)...)
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("%v = %d\n%s%s", arguments, result.ExitCode, result.Stdout, result.Stderr)
	}
	return nil
}

func engineRun(ctx context.Context, stdin []byte, arguments ...string) (adapter.Result, error) {
	path, err := exec.LookPath(zookeeperEngine)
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
