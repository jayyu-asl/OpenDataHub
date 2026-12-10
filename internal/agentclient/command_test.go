package agentclient_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
)

const (
	zookeeperStop = "/opt/odh/bundles/zookeeper-3.10.0/zookeeper/bin/zkServer.sh --config /etc/zookeeper/zookeeper-voter/conf stop"
	zookeeperConf = "/etc/zookeeper/zookeeper-voter/conf/zoo.cfg"
	roleAccount   = "odh-zookeeper"
	agentAccount  = "odh-agent"
)

type commandHost struct {
	answer  map[string]string
	failure map[string]string
	status  map[string]int32
	calls   []call
	inputs  [][]byte
}

func (h *commandHost) run(_ context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
	h.calls = append(h.calls, call{path: path, arguments: arguments})
	h.inputs = append(h.inputs, stdin)
	key := path + " " + strings.Join(arguments, " ")
	stderr, failed := h.failure[key]
	if !failed {
		return h.answer[key], "", nil
	}
	if status, exits := h.status[key]; exits {
		return h.answer[key], stderr, agentclient.Exit{Status: status}
	}
	return h.answer[key], stderr, errors.New(stderr)
}

func (h *commandHost) lines() []string {
	lines := make([]string, 0, len(h.calls))
	for _, recorded := range h.calls {
		lines = append(lines, recorded.commandLine())
	}
	return lines
}

func (h *commandHost) sudo() []string {
	sudo := make([]string, 0, len(h.calls))
	for _, line := range h.lines() {
		if strings.HasPrefix(line, entry.SudoPath) {
			sudo = append(sudo, line)
		}
	}
	return sudo
}

func runEffect(argv ...string) *agentv1.Effect {
	return &agentv1.Effect{Kind: effect.KindRunCommand, Argv: argv}
}

func zookeeperStopCommand() privilege.Command {
	fields := strings.Fields(zookeeperStop)
	return privilege.Command{
		Entry:   entry.Entry{Command: fields[0], Arguments: fields[1:], RunAs: roleAccount},
		Account: agentAccount,
	}
}

func TestAnAdmittedCommandRunsTheEntryThroughSudoAndCarriesItsOutput(t *testing.T) {
	line := entry.SudoPath + " " + entry.NonInteractive + " /usr/bin/systemctl stop odh-datanode-dn1.service"
	host := &commandHost{answer: map[string]string{line: "stopped\n"}}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	worked := executor.Execute(context.Background(), runEffect("/usr/bin/systemctl", "stop", "odh-datanode-dn1.service"), effect.ProbeCommandCompleted)
	if worked.RefusalKind != "" {
		t.Fatalf("worked = %+v, want the admitted command to run", worked)
	}
	if worked.Probe != effect.ProbeCommandCompleted || worked.ObservedState != effect.StateCompleted {
		t.Fatalf("worked = %+v, want the command probe reading completed", worked)
	}
	if got := host.sudo(); len(got) != 1 || got[0] != line {
		t.Fatalf("the agent ran %v, want the admitted entry through sudo", host.lines())
	}
	if string(worked.Stdout) != "stopped\n" || string(worked.Stderr) != "" {
		t.Fatalf("worked output = %q / %q, want what the command wrote", worked.Stdout, worked.Stderr)
	}
	for _, ran := range host.lines() {
		if strings.Contains(ran, "is-active") {
			t.Fatalf("the run kind read a systemd unit state: %q", ran)
		}
	}
}

func TestACommandNoEntryAdmitsIsRefusedBeforeItRuns(t *testing.T) {
	host := &commandHost{answer: map[string]string{}}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	worked := executor.Execute(context.Background(), runEffect(strings.Fields(zookeeperStop)...), effect.ProbeCommandCompleted)
	if worked.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want a policy refusal", worked)
	}
	if worked.Operation != "run_command" || worked.Command != zookeeperStop || worked.MissingList != agentAccount {
		t.Fatalf("refusal = %+v, want the command and the agent's list named", worked)
	}
	if len(host.calls) != 0 {
		t.Fatalf("the refused command ran: %v", host.lines())
	}
}

func TestTheEntriesRunAsAccountBoundsTheCommand(t *testing.T) {
	admitted := admission(t).WithCommands([]privilege.Command{zookeeperStopCommand()})
	line := entry.SudoPath + " " + entry.NonInteractive + " -u " + roleAccount + " " + zookeeperStop
	host := &commandHost{answer: map[string]string{line: "stopped\n"}}
	executor := agentclient.Executor{Admission: admitted, Run: host.run}

	worked := executor.Execute(context.Background(), runEffect(strings.Fields(zookeeperStop)...), effect.ProbeCommandCompleted)
	if worked.RefusalKind != "" {
		t.Fatalf("worked = %+v, want the admitted command to run", worked)
	}
	if got := host.lines(); len(got) != 1 || got[0] != line {
		t.Fatalf("the agent ran %v, want sudo to name the entry's run-as account and not root", got)
	}
	if strings.Contains(host.lines()[0], "-u root") {
		t.Fatalf("the command ran as root: %q", host.lines()[0])
	}
}

func TestAReadOnlyCommandRunsAsTheAgentsOwnAccountWithoutSudo(t *testing.T) {
	host := &commandHost{answer: map[string]string{"/usr/bin/cat " + zookeeperConf: "clientPort=2181\n"}}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	worked := executor.Execute(context.Background(), runEffect("/usr/bin/cat", zookeeperConf), effect.ProbeCommandCompleted)
	if worked.RefusalKind != "" {
		t.Fatalf("worked = %+v, want the read-only read to run", worked)
	}
	if got := host.sudo(); len(got) != 0 {
		t.Fatalf("the read-only read ran through sudo: %v", got)
	}
	if got := host.lines(); len(got) != 1 || got[0] != "/usr/bin/cat "+zookeeperConf {
		t.Fatalf("the agent ran %v, want the plain read-only read", got)
	}
	if string(worked.Stdout) != "clientPort=2181\n" {
		t.Fatalf("worked stdout = %q, want the read's answer", worked.Stdout)
	}
}

func TestAVariableCountUnitAdmitsAFamilyAndACommandOutsideItIsRefused(t *testing.T) {
	host := &commandHost{answer: map[string]string{}}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	admitted := executor.Execute(context.Background(), runEffect("/usr/bin/systemctl", "restart", "odh-datanode-dn9.service"), effect.ProbeCommandCompleted)
	if admitted.RefusalKind != "" {
		t.Fatalf("worked = %+v, want the family wildcard to admit the instance", admitted)
	}

	refused := executor.Execute(context.Background(), runEffect("/usr/bin/systemctl", "restart", "odh-worker-dn9.service"), effect.ProbeCommandCompleted)
	if refused.RefusalKind != effect.RefusalPolicyRefused || refused.Command != "/usr/bin/systemctl restart odh-worker-dn9.service" {
		t.Fatalf("worked = %+v, want the command outside the family refused", refused)
	}
	if refused.MissingList != agentAccount {
		t.Fatalf("refusal names the list %q, want %q", refused.MissingList, agentAccount)
	}
}

func TestACommandThatExitsNonZeroStillCarriesItsStatusAndItsOutput(t *testing.T) {
	line := entry.SudoPath + " " + entry.NonInteractive + " /usr/bin/systemctl restart odh-datanode-dn1.service"
	host := &commandHost{
		answer:  map[string]string{line: "half\ndone\n"},
		failure: map[string]string{line: "unit not found\n"},
		status:  map[string]int32{line: 3},
	}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	worked := executor.Execute(context.Background(), runEffect("/usr/bin/systemctl", "restart", "odh-datanode-dn1.service"), effect.ProbeCommandCompleted)
	if worked.RefusalKind != "" {
		t.Fatalf("worked = %+v, want a non-zero exit reported rather than refused", worked)
	}
	if worked.ExitStatus != 3 {
		t.Fatalf("exit status = %d, want 3", worked.ExitStatus)
	}
	if string(worked.Stdout) != "half\ndone\n" || string(worked.Stderr) != "unit not found\n" {
		t.Fatalf("worked output = %q / %q, want what the command wrote", worked.Stdout, worked.Stderr)
	}
	if worked.ObservedState != effect.StateCompleted {
		t.Fatalf("observed state = %q, want the command recorded as completed", worked.ObservedState)
	}
}

func TestAnOutputStreamIsBoundedAndTheRecordMarksTheTruncation(t *testing.T) {
	line := entry.SudoPath + " " + entry.NonInteractive + " /usr/bin/systemctl restart odh-datanode-dn1.service"
	host := &commandHost{answer: map[string]string{line: strings.Repeat("x", 8<<10+128)}}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	worked := executor.Execute(context.Background(), runEffect("/usr/bin/systemctl", "restart", "odh-datanode-dn1.service"), effect.ProbeCommandCompleted)
	if len(worked.Stdout) != 8<<10 || !worked.StdoutTruncated {
		t.Fatalf("stdout = %d bytes at truncation %v, want the first 8 KiB marked truncated", len(worked.Stdout), worked.StdoutTruncated)
	}
	if len(worked.Stderr) != 0 || worked.StderrTruncated {
		t.Fatalf("stderr = %q truncated %v, want no error output and no mark", worked.Stderr, worked.StderrTruncated)
	}
}

func TestTheStandardInputReachesTheCommand(t *testing.T) {
	host := &commandHost{answer: map[string]string{entry.SudoPath + " " + entry.NonInteractive + " /usr/bin/systemctl restart odh-datanode-dn1.service": ""}}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	work := runEffect("/usr/bin/systemctl", "restart", "odh-datanode-dn1.service")
	work.Stdin = []byte("line one\nline two\n")
	if worked := executor.Execute(context.Background(), work, effect.ProbeCommandCompleted); worked.RefusalKind != "" {
		t.Fatalf("worked = %+v, want the command to run", worked)
	}
	if len(host.inputs) != 1 || string(host.inputs[0]) != "line one\nline two\n" {
		t.Fatalf("the command read %q, want the effect's standard input", host.inputs)
	}
}

func TestASudoDenialOfAnAdmittedCommandStaysAPolicyRefusal(t *testing.T) {
	line := entry.SudoPath + " " + entry.NonInteractive + " /usr/bin/systemctl stop odh-datanode-dn1.service"
	host := &commandHost{
		answer:  map[string]string{},
		failure: map[string]string{line: "sudo: a password is required\n"},
		status:  map[string]int32{line: 1},
	}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	worked := executor.Execute(context.Background(), runEffect("/usr/bin/systemctl", "stop", "odh-datanode-dn1.service"), effect.ProbeCommandCompleted)
	if worked.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want the operating system's refusal read as a policy refusal", worked)
	}
	if worked.Command != "/usr/bin/systemctl stop odh-datanode-dn1.service" || worked.MissingList != agentAccount {
		t.Fatalf("refusal = %+v, want the command and the list named", worked)
	}
	if len(worked.MissingPrivileges) != 1 || worked.MissingPrivileges[0] != worked.Command {
		t.Fatalf("missing privileges = %+v, want the literal command line", worked.MissingPrivileges)
	}
}

func TestAnEffectThatNamesAUnitOrCarriesAUnitProbeIsNeverARunCommand(t *testing.T) {
	host := &commandHost{answer: map[string]string{}}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	work := runEffect("/usr/bin/systemctl", "stop", "odh-datanode-dn1.service")
	work.Unit = "odh-datanode-dn1.service"
	if worked := executor.Execute(context.Background(), work, effect.ProbeCommandCompleted); worked.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want a run command that names a unit refused", worked)
	}

	work = runEffect("/usr/bin/systemctl", "stop", "odh-datanode-dn1.service")
	work.Target = "patroni"
	if worked := executor.Execute(context.Background(), work, effect.ProbeCommandCompleted); worked.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want a run command that names a target refused", worked)
	}

	work = runEffect("/usr/bin/systemctl", "stop", "odh-datanode-dn1.service")
	if worked := executor.Execute(context.Background(), work, effect.ProbeUnitActive); worked.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want the run kind refused under a unit probe", worked)
	}
	if len(host.calls) != 0 {
		t.Fatalf("a refused run command ran: %v", host.lines())
	}
}

func TestAnObservedRunCommandReadsNoTargetState(t *testing.T) {
	host := &commandHost{answer: map[string]string{}}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	worked := executor.Observe(context.Background(), runEffect("/usr/bin/systemctl", "stop", "odh-datanode-dn1.service"), effect.ProbeCommandCompleted)
	if len(host.calls) != 0 {
		t.Fatalf("observing a command ran %v, want nothing", host.lines())
	}
	if worked.ObservedState != "" || worked.RefusalKind != "" {
		t.Fatalf("worked = %+v, want no reading for a command", worked)
	}
}

func TestARunCommandCarriesOneLiteralArgumentVectorAndNothingElse(t *testing.T) {
	host := &commandHost{answer: map[string]string{}}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	for _, argv := range [][]string{
		{},
		{"/usr/bin/systemctl", "stop", "odh-datanode-*.service"},
		{"/usr/bin/systemctl", "stop", "odh-datanode-dn1.service; reboot"},
		{"/bin/sh", "-c", "reboot"},
		{"/usr/bin/sudo", "/usr/bin/systemctl", "stop", "odh-datanode-dn1.service"},
	} {
		worked := executor.Execute(context.Background(), runEffect(argv...), effect.ProbeCommandCompleted)
		if worked.RefusalKind == "" {
			t.Fatalf("%q ran, want a refusal", strings.Join(argv, " "))
		}
	}
	if len(host.calls) != 0 {
		t.Fatalf("a refused command ran: %v", host.lines())
	}
}

func TestTheAgentListIsTheOnlyAccountARefusalNames(t *testing.T) {
	if got, want := admission(t).Account, manifest(t).Accounts[rolemanifest.Agent].Name; got != want {
		t.Fatalf("admission account = %q, want the agent's list %q", got, want)
	}
}
