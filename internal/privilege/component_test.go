package privilege_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/zookeeper"
	"github.com/jayyu-asl/OpenDataHub/internal/definition"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/sudoers"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	nativeAction = "zookeeper-setquota"
	stopText     = "--config /etc/zookeeper/zookeeper-voter/conf stop"
)

type componentHost struct {
	commands      []string
	stopped       bool
	configuration string
}

func (h *componentHost) Run(_ context.Context, argv []string, _ []byte) (adapter.Result, error) {
	h.commands = append(h.commands, strings.Join(argv, " "))
	switch {
	case argv[0] == "/usr/bin/cat" && strings.HasSuffix(argv[1], "zoo.cfg"):
		return adapter.Result{Stdout: h.configuration}, nil
	case argv[0] == "/usr/bin/cat":
		return adapter.Result{Stdout: "1\n"}, nil
	case argv[0] == "/usr/bin/nc":
		if argv[3] == "127.0.0.1" && h.stopped {
			return adapter.Result{ExitCode: 1}, nil
		}
		return adapter.Result{Stdout: "Mode: follower\n"}, nil
	case strings.HasSuffix(argv[0], "/zkServer.sh"):
		h.stopped = true
		return adapter.Result{}, nil
	}
	if strings.Contains(strings.Join(argv, " "), "listquota") {
		return adapter.Result{Stdout: "count=1000,bytes=0\n"}, nil
	}
	return adapter.Result{}, nil
}

func componentBundle(t *testing.T) string {
	t.Helper()

	bundle, err := testResolver(zookeeper.Artifact)
	if err != nil {
		t.Fatalf("resolve the ZooKeeper bundle: %v", err)
	}
	return bundle.PayloadRoot + "/" + bundle.Identity
}

func componentAdapter(t *testing.T) *zookeeper.Adapter {
	t.Helper()

	registry, err := definition.LoadAll("../../contracts/definitions", "../../contracts/definitions/definition.schema.json")
	if err != nil {
		t.Fatalf("load the shipped definitions: %v", err)
	}
	declaration, declared := registry.Lookup(zookeeper.Identity())
	if !declared {
		t.Fatal("the shipped definitions carry no ZooKeeper definition")
	}
	selected, err := zookeeper.New(declaration, zookeeper.Options{PayloadRoot: componentBundle(t)})
	if err != nil {
		t.Fatalf("build the ZooKeeper adapter: %v", err)
	}
	return selected
}

func newComponentHost(t *testing.T) *componentHost {
	t.Helper()

	return &componentHost{configuration: "tickTime=2000\ninitLimit=10\nsyncLimit=5\nclientPort=2181\nclientPortAddress=127.0.0.1\ndataDir=/srv/zk1/var/lib/zookeeper\nserver.1=127.0.0.1:2888:3888\nserver.2=127.0.0.2:2888:3888\nserver.3=127.0.0.3:2888:3888\n"}
}

func issuedLine(t *testing.T, host *componentHost, prefix string) string {
	t.Helper()

	for _, command := range host.commands {
		if strings.HasPrefix(command, prefix) {
			return command
		}
	}
	t.Fatalf("the adapter issued no command starting %q: %v", prefix, host.commands)
	return ""
}

func entryOf(t *testing.T, emitted privilege.Emitted, text string) privilege.Entry {
	t.Helper()

	list := listFor(t, emitted, rolemanifest.Agent)
	for _, item := range list.Entries {
		if item.Text() == text {
			return item
		}
	}
	t.Fatalf("the agent's list carries no entry %q", text)
	return privilege.Entry{}
}

func TestTheDrainStopIsAnAgentListEntryTheAdapterIssuesAndTheRoleAccountRuns(t *testing.T) {
	emitted := emit(t, starterSet(t))
	list := listFor(t, emitted, rolemanifest.Agent)

	for _, instance := range zookeeperInstances(t) {
		host := newComponentHost(t)
		if _, err := componentAdapter(t).Drain(context.Background(), request(instance), host); err != nil {
			t.Fatalf("the drain of %s refused: %v", instance, err)
		}
		stop := issuedLine(t, host, componentBundle(t)+"/bin/zkServer.sh ")
		if stop != componentBundle(t)+"/bin/zkServer.sh "+stopText {
			t.Fatalf("the drain of %s issued %q, want the entry's literal text", instance, stop)
		}
		entry := entryOf(t, emitted, stop)
		if entry.Command.RunAs != zookeeperRoleAccount {
			t.Fatalf("the stop entry runs as %q, want the ZooKeeper role account", entry.Command.RunAs)
		}
		if !list.Admits(stop) {
			t.Fatalf("the agent's list does not admit the stop the adapter issues: %q", stop)
		}
	}
	if count := strings.Count(list.Sudoers, componentBundle(t)+"/bin/zkServer.sh "); count != 1 {
		t.Fatalf("the agent's list carries %d stop entries, want one entry that covers every instance", count)
	}
}

func TestTheNativeReadbackIsAnAgentListEntryTheAdapterIssuesAndTheRoleAccountRuns(t *testing.T) {
	emitted := emit(t, starterSet(t))
	list := listFor(t, emitted, rolemanifest.Agent)

	for _, instance := range zookeeperInstances(t) {
		host := newComponentHost(t)
		action := adapter.ActionRequest{Request: request(instance), Action: nativeAction}
		if _, err := componentAdapter(t).Action(context.Background(), action, host); err != nil {
			t.Fatalf("the native action on %s refused: %v", instance, err)
		}
		readback := issuedLine(t, host, componentBundle(t)+"/bin/zkCli.sh -server 127.0.0.1:2181 listquota")
		if readback != componentBundle(t)+"/bin/zkCli.sh -server 127.0.0.1:2181 listquota /zookeeper" {
			t.Fatalf("the action on %s issued %q, want the entry's literal text", instance, readback)
		}
		entry := entryOf(t, emitted, readback)
		if entry.Command.RunAs != zookeeperRoleAccount {
			t.Fatalf("the readback entry runs as %q, want the ZooKeeper role account", entry.Command.RunAs)
		}
		if !list.Admits(readback) {
			t.Fatalf("the agent's list does not admit the readback the adapter issues: %q", readback)
		}
	}
	if count := strings.Count(list.Sudoers, componentBundle(t)+"/bin/zkCli.sh -server 127.0.0.1\\:2181 listquota"); count != 1 {
		t.Fatalf("the agent's list carries %d readback entries, want one entry that covers every instance", count)
	}
}

func zookeeperInstances(t *testing.T) []string {
	t.Helper()

	for _, family := range starterSet(t).Families {
		if family.Family != zookeeper.ID {
			continue
		}
		for _, role := range family.Roles {
			if role.Role == zookeeper.Role {
				return role.Instances.Values
			}
		}
	}
	t.Fatal("the role manifest declares no ZooKeeper voter")
	return nil
}

func TestTheAdapterNamesNoAccountInAnyCommand(t *testing.T) {
	host := newComponentHost(t)

	if _, err := componentAdapter(t).Drain(context.Background(), request("zk1"), host); err != nil {
		t.Fatalf("the drain refused: %v", err)
	}
	action := adapter.ActionRequest{Request: request("zk2"), Action: nativeAction}
	if _, err := componentAdapter(t).Action(context.Background(), action, host); err != nil {
		t.Fatalf("the native action refused: %v", err)
	}

	for _, command := range host.commands {
		for _, named := range []string{"runuser", "-u "} {
			if strings.Contains(command, named) {
				t.Fatalf("the adapter named %q in %q, which the entry carries instead", named, command)
			}
		}
		for _, field := range strings.Fields(command) {
			if field == zookeeperRoleAccount || field == agentAccount {
				t.Fatalf("the adapter named the account %q as a run-as in %q, which the entry carries instead", field, command)
			}
		}
	}
}

func TestTheAdmissionRunsTheDeclaredCommandsAsTheAccountTheDeclarationNames(t *testing.T) {
	manifest := starterSet(t)
	admission := privilege.Admit(manifest)

	for _, argv := range [][]string{
		{componentBundle(t) + "/bin/zkServer.sh", "--config", "/etc/zookeeper/zookeeper-voter/conf", "stop"},
		{componentBundle(t) + "/bin/zkCli.sh", "-server", "127.0.0.1:2181", "listquota", "/zookeeper"},
	} {
		command, admitted := admission.Command(argv)
		if !admitted {
			t.Fatalf("the declared command %q was refused", strings.Join(argv, " "))
		}
		if command.Entry.RunAs != "odh-zookeeper" {
			t.Fatalf("admitted run-as = %q, want the account the declaration names", command.Entry.RunAs)
		}
		if command.Account != manifest.Accounts[rolemanifest.Agent].Name {
			t.Fatalf("admitted account = %q, want the agent's list", command.Account)
		}
		if got := strings.Join(command.Entry.SudoArgv(), " "); !strings.HasPrefix(got, "/usr/bin/sudo -n -u odh-zookeeper ") {
			t.Fatalf("sudo argv = %q, want the entry's run-as account before the command", got)
		}
	}
}

func TestTheAdmissionMatchesTheDeclaredShapeRatherThanOneBundleDirectory(t *testing.T) {
	manifest := starterSet(t)
	admission := privilege.Admit(manifest)
	emitted := emit(t, manifest)

	pinned := componentBundle(t) + "/bin/zkServer.sh"
	unpinned := manifest.Roots.Payload + "/zookeeper-3.10.0-rebuilt/bin/zkServer.sh"
	for _, executable := range []string{pinned, unpinned} {
		argv := []string{executable, "--config", "/etc/zookeeper/zookeeper-voter/conf", "stop"}
		if _, admitted := admission.Command(argv); !admitted {
			t.Fatalf("the declared shape did not admit %q", strings.Join(argv, " "))
		}
	}
	if listFor(t, emitted, rolemanifest.Agent).Admits(strings.Join([]string{unpinned, "--config", "/etc/zookeeper/zookeeper-voter/conf", "stop"}, " ")) {
		t.Fatalf("the agent's list pins one bundle directory, so it cannot admit %q", unpinned)
	}

	for _, refused := range [][]string{
		{manifest.Roots.Payload + "/bin/zkServer.sh", "--config", "/etc/zookeeper/zookeeper-voter/conf", "stop"},
		{manifest.Roots.Payload + "/a/b/bin/zkServer.sh", "--config", "/etc/zookeeper/zookeeper-voter/conf", "stop"},
		{manifest.Roots.Payload + "/zookeeper-3.10.0/bin/zkServer.sh", "--config", "/etc/zookeeper/zookeeper-voter/conf", "start"},
		{manifest.Roots.Payload + "/zookeeper-3.10.0/bin/zkCli.sh", "-server", "127.0.0.1:2181", "setquota", "-n", "1000", "/zookeeper"},
		{manifest.Roots.Payload + "/zookeeper-3.10.0/bin/zkCli.sh", "-server", "127.0.0.1:2181", "listquota"},
		{"/usr/local/bin/zkServer.sh", "--config", "/etc/zookeeper/zookeeper-voter/conf", "stop"},
	} {
		if command, admitted := admission.Command(refused); admitted {
			t.Fatalf("%q was admitted through %q, want a refusal", strings.Join(refused, " "), command.Entry.Text())
		}
	}
}

func TestTheManagerListNeverCarriesAComponentCommand(t *testing.T) {
	emitted := emit(t, starterSet(t))

	for _, item := range listFor(t, emitted, rolemanifest.Manager).Entries {
		if item.Command.RunAs != "" {
			t.Fatalf("the manager's list runs %q as %q", item.Text(), item.Command.RunAs)
		}
	}
}

func TestALineEscapesWhatSudoersReadsAsSyntax(t *testing.T) {
	item := privilege.Entry{Command: entry.Entry{
		Command:   "/opt/odh/bundles/zookeeper-3.10.0/bin/zkCli.sh",
		Arguments: []string{"-server", "127.0.0.1:2181", "listquota", "/zookeeper"},
		RunAs:     "odh-zookeeper",
	}}
	list := privilege.List{Account: "odh-agent", Entries: []privilege.Entry{item}}

	line := list.Line(item)
	if !strings.Contains(line, `127.0.0.1\:2181`) {
		t.Fatalf("the rendered line = %q, want the address escaped", line)
	}

	listing, err := sudoers.ParseListing("(odh-zookeeper) NOPASSWD: " + item.Command.SudoText())
	if err != nil {
		t.Fatalf("the rendered line does not parse as sudoers: %v", err)
	}
	if granted := listing.Admitted(); len(granted) != 1 || granted[0] != item.Command.Command+" "+strings.Join(item.Command.Arguments, " ") {
		t.Fatalf("the parsed line grants %v, want the entry's own text", granted)
	}
}

func zookeeperVoter(t *testing.T, manifest rolemanifest.Manifest) (rolemanifest.Family, int, rolemanifest.Role) {
	t.Helper()

	for _, family := range manifest.Families {
		if family.Family != zookeeper.ID {
			continue
		}
		for index, role := range family.Roles {
			if role.Role == zookeeper.Role {
				return family, index, role
			}
		}
	}
	t.Fatal("the role manifest declares no ZooKeeper voter")
	return rolemanifest.Family{}, 0, rolemanifest.Role{}
}

func replaceFamily(manifest rolemanifest.Manifest, family rolemanifest.Family) rolemanifest.Manifest {
	for index, declared := range manifest.Families {
		if declared.Family == family.Family {
			manifest.Families[index] = family
		}
	}
	return manifest
}

func refusalOf(t *testing.T, manifest rolemanifest.Manifest, rule string) {
	t.Helper()

	_, err := privilege.Emit(manifest, testResolver)
	if err == nil {
		t.Fatalf("the emitter accepted a declaration whose unit names a %s the manifest does not declare", rule)
	}
	refusal, ok := err.(*privilege.Refusal)
	if !ok || refusal.Rule != rule {
		t.Fatalf("the refusal = %v, want %s", err, rule)
	}
}

func TestAUnitThatRunsAsAnUndeclaredAccountIsRefused(t *testing.T) {
	manifest := starterSet(t)
	family, index, role := zookeeperVoter(t, manifest)
	role.Units[0].User = "odh-other"
	family.Roles[index] = role

	refusalOf(t, replaceFamily(manifest, family), privilege.RuleForbiddenAccount)
}

func TestAUnitTheRoleDoesNotDeclareForAnInstanceIsRefused(t *testing.T) {
	manifest := starterSet(t)
	family, index, role := zookeeperVoter(t, manifest)
	role.Units[0].Name = "odh-zookeeper-voter-zz9.service"
	family.Roles[index] = role

	refusalOf(t, replaceFamily(manifest, family), privilege.RuleForbiddenCommand)
}

func TestAUnitThatNamesAnUndeclaredPathIsRefused(t *testing.T) {
	manifest := starterSet(t)
	family, index, role := zookeeperVoter(t, manifest)
	role.Units[0].ExecStart = "{payload}/bin/zkServer.sh --config /etc/undeclared/conf start-foreground"
	family.Roles[index] = role

	refusalOf(t, replaceFamily(manifest, family), privilege.RuleForbiddenDestination)
}

func TestAReadbackThatNamesAnUndeclaredExecutableIsRefused(t *testing.T) {
	manifest := starterSet(t)
	manifest.NativeActions[0].Executable = "../bin/zkCli.sh"

	refusalOf(t, manifest, privilege.RuleForbiddenCommand)
}

func request(instance string) adapter.Request {
	return adapter.Request{
		Definition: zookeeper.Identity(),
		Service:    zookeeper.ID,
		Role:       zookeeper.Role,
		Instance:   instance,
		Operation:  adapter.OperationDrain,
		Desired:    map[string]string{},
	}
}
