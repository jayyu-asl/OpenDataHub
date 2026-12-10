package agentclient_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
)

const zookeeperReadbackArguments = "-server 127.0.0.1:2181 listquota /zookeeper"

func zookeeperReadbackArgv(bundle string) []string {
	return []string{bundle + "/bin/zkCli.sh", "-server", "127.0.0.1:2181", "listquota", "/zookeeper"}
}

func TestTheDeclaredComponentCommandRunsThroughItsRunAsAccount(t *testing.T) {
	argv := zookeeperReadbackArgv("/opt/odh/bundles/zookeeper-3.10.0")
	line := "/usr/bin/sudo -n -u " + roleAccount + " " + strings.Join(argv, " ")
	host := &commandHost{answer: map[string]string{line: "count=1000,bytes=0\n"}}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	worked := executor.Execute(context.Background(), runEffect(argv...), effect.ProbeCommandCompleted)
	if worked.RefusalKind != "" {
		t.Fatalf("worked = %+v, want the declared command to run", worked)
	}
	if got := host.lines(); len(got) != 1 || got[0] != line {
		t.Fatalf("the agent ran %v, want the entry's run-as account and nothing else", got)
	}
	if string(worked.Stdout) != "count=1000,bytes=0\n" {
		t.Fatalf("worked stdout = %q, want what the command wrote", worked.Stdout)
	}
}

func TestABundleDirectoryTheListDoesNotPinIsRefusedByTheHostAndRecorded(t *testing.T) {
	argv := zookeeperReadbackArgv("/opt/odh/bundles/zookeeper-3.10.0-rebuilt")
	line := "/usr/bin/sudo -n -u " + roleAccount + " " + strings.Join(argv, " ")
	host := &commandHost{failure: map[string]string{line: "Sorry, user odh-agent is not allowed to execute '" +
		argv[0] + " " + zookeeperReadbackArguments + "' as " + roleAccount + "."}}
	executor := agentclient.Executor{Admission: admission(t), Run: host.run}

	worked := executor.Execute(context.Background(), runEffect(argv...), effect.ProbeCommandCompleted)
	if worked.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("worked = %+v, want the account's own sudoers refusal recorded as a policy refusal", worked)
	}
	if worked.MissingList != agentAccount {
		t.Fatalf("refusal names the list %q, want %q", worked.MissingList, agentAccount)
	}
	if worked.Command != strings.Join(argv, " ") {
		t.Fatalf("refusal names the command %q", worked.Command)
	}
	if len(worked.MissingPrivileges) != 1 || worked.MissingPrivileges[0] != worked.Command {
		t.Fatalf("missing privileges = %v, want the one command the host refused", worked.MissingPrivileges)
	}
	if len(host.calls) != 1 {
		t.Fatalf("the agent ran the command %d times, want one attempt and no retry: %v", len(host.calls), host.lines())
	}
}
