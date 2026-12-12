package seamb_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/agentcommand"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	commandUnit     = "odh-datanode-dn7.service"
	admittedCommand = "/usr/bin/systemctl stop " + commandUnit
	admittedLine    = entry.SudoPath + " " + entry.NonInteractive + " " + admittedCommand
	refusedCommand  = "/opt/odh/bundles/zookeeper-3.10.0/zookeeper/bin/zkServer.sh --config /etc/zookeeper/zookeeper-voter/conf stop"
	readOnlyCommand = "/usr/bin/cat /etc/odh-agent/agent.yaml"
)

type commandHost struct {
	answers  map[string]string
	failures map[string]string
	status   map[string]int32
	calls    []string
}

func (h *commandHost) run(_ context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
	line := path + " " + strings.Join(arguments, " ")
	h.calls = append(h.calls, line)
	if failure, failed := h.failures[line]; failed {
		return h.answers[line], failure, agentclient.Exit{Status: h.status[line]}
	}
	return h.answers[line], "", nil
}

type commandOutcome struct {
	result adapter.Result
	err    error
}

func commandSeam(t *testing.T, database storetest.Database) (*fixture, provisioned, *store.DB) {
	t.Helper()

	f := newFixture(t, database.DSN)
	manager := f.startManager(t, build(t, "controller"), f.config(t))
	waitForChannel(t, f, manager, f.agentAddress)
	db := openDatabase(t, database.DSN)
	ready := provision(t, db, f)
	waitForEnrollment(t, db, ready.host.HostID, agentState(t, ready.agentDir).AgentID)
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("manager log:\n%s", manager.output())
		}
	})
	return f, ready, db
}

func emittedAdmission(t *testing.T) privilege.Admission {
	t.Helper()

	manifest, err := rolemanifest.Load(
		filepath.Join(repositoryRoot(t), "contracts", "roles", "starter-set.json"),
		filepath.Join(repositoryRoot(t), "contracts", "roles", "role-manifest.schema.json"),
	)
	if err != nil {
		t.Fatalf("load the declared role manifest: %v", err)
	}
	return privilege.Admit(manifest)
}

func runThroughTheManager(t *testing.T, ready provisioned, command string) <-chan commandOutcome {
	t.Helper()

	service, err := agentcommand.New(agentcommand.Options{
		Operations: ready.operations,
		Attempts:   ready.attempts,
		Interval:   50 * time.Millisecond,
		Timeout:    30 * time.Second,
	})
	if err != nil {
		t.Fatalf("build the command service: %v", err)
	}
	delivered := make(chan commandOutcome, 1)
	go func() {
		result, err := service.Run(context.Background(), agentcommand.Request{
			Scope:     clusterName,
			Hostname:  hostName,
			Operation: "drain",
			Argv:      strings.Fields(command),
			Actor:     administrator().Identity,
			Effective: administrator().Effective,
		})
		delivered <- commandOutcome{result: result, err: err}
	}()
	return delivered
}

func answer(t *testing.T, delivered <-chan commandOutcome) commandOutcome {
	t.Helper()

	select {
	case got := <-delivered:
		return got
	case <-time.After(60 * time.Second):
		t.Fatal("the command service never answered")
		return commandOutcome{}
	}
}

func waitForCommand(t *testing.T, client agentv1.AgentChannelClient, agentID string, db *store.DB) *agentv1.ClaimResponse {
	t.Helper()

	deadline := time.Now().Add(30 * time.Second)
	for {
		claimed := claimWork(t, client, agentID, currentEpoch(t, db))
		if claimed.GetHasWork() {
			return claimed
		}
		if time.Now().After(deadline) {
			t.Fatalf("claim = %+v, want the command the manager submitted", claimed)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func deliverCommand(t *testing.T, f *fixture, db *store.DB, ready provisioned, executor agentclient.Executor) *agentv1.ClaimResponse {
	t.Helper()

	client := agentChannelClient(t, f, ready.agentDir)
	state := agentState(t, ready.agentDir)
	claimed := waitForCommand(t, client, state.AgentID, db)
	acknowledged, err := client.Ack(context.Background(), &agentv1.AckRequest{
		AgentId:   state.AgentID,
		AttemptId: claimed.GetAttemptId(),
		Fence:     claimed.GetFence(),
	})
	if err != nil || !acknowledged.GetAccepted() {
		t.Fatalf("ack = %+v (%v), want accepted", acknowledged, err)
	}

	worked := executor.Execute(context.Background(), claimed.GetEffect(), claimed.GetProbe())
	outcome := effect.OutcomeObserved
	if worked.RefusalKind != "" {
		outcome = effect.OutcomeFailed
	}
	response, err := client.Result(context.Background(), &agentv1.ResultRequest{
		AgentId:           state.AgentID,
		AttemptId:         claimed.GetAttemptId(),
		Fence:             claimed.GetFence(),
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
	})
	if err != nil || !response.GetAccepted() {
		t.Fatalf("record the result = %+v (%v)", response, err)
	}
	return claimed
}

func TestACommandTheManagerCannotDispatchIsRefusedBeforeAnythingIsRecorded(t *testing.T) {
	t.Parallel()

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		_, ready, db := commandSeam(t, database)
		service, err := agentcommand.New(agentcommand.Options{Operations: ready.operations, Attempts: ready.attempts})
		if err != nil {
			t.Fatalf("build the command service: %v", err)
		}

		result, err := service.Run(context.Background(), agentcommand.Request{
			Scope:     clusterName,
			Hostname:  hostName,
			Operation: "drain",
			Actor:     administrator().Identity,
			Effective: administrator().Effective,
		})
		var failure agentcommand.Failure
		if !errors.As(err, &failure) || failure.Reason != agentcommand.ReasonMalformed {
			t.Fatalf("run = %+v (%v), want the malformed-command refusal", result, err)
		}
		if n := count(t, db, "SELECT count(*) FROM operation"); n != 0 {
			t.Fatalf("operations = %d, want none for a command with no argument vector", n)
		}
	})
}

func TestTheManagerRunsTheAdmittedCommandThroughTheAgentAndRecordsItsOutput(t *testing.T) {
	t.Parallel()

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		f, ready, db := commandSeam(t, database)
		host := &commandHost{
			answers:  map[string]string{admittedLine: "stopped\n"},
			failures: map[string]string{admittedLine: "warning: slow stop\n"},
			status:   map[string]int32{admittedLine: 4},
		}
		executor := agentclient.Executor{Admission: emittedAdmission(t), Run: host.run}

		delivered := runThroughTheManager(t, ready, admittedCommand)
		claimed := deliverCommand(t, f, db, ready, executor)

		got := answer(t, delivered)
		if got.err != nil {
			t.Fatalf("run the command: %v", got.err)
		}
		if got.result.ExitCode != 4 || got.result.Stdout != "stopped\n" || got.result.Stderr != "warning: slow stop\n" {
			t.Fatalf("result = %+v, want the command's own status and output", got.result)
		}
		if ran := strings.Join(host.calls, "\n"); ran != admittedLine {
			t.Fatalf("the agent ran %q, want the admitted entry through sudo and nothing else", ran)
		}

		var exitStatus int32
		var stdout, stderr, digest string
		var satisfying bool
		query := db.Rebind("SELECT exit_status, stdout, stderr, satisfies_success, evidence_digest FROM observation WHERE attempt_id = ?")
		if err := db.SQL().QueryRowContext(context.Background(), query, claimed.GetAttemptId()).Scan(&exitStatus, &stdout, &stderr, &satisfying, &digest); err != nil {
			t.Fatalf("read the observation: %v", err)
		}
		if exitStatus != 4 || stdout != "stopped\n" || stderr != "warning: slow stop\n" || !satisfying {
			t.Fatalf("observation = %d / %q / %q satisfying %v, want the command's own answer", exitStatus, stdout, stderr, satisfying)
		}
		recomputed := attempt.Evidence{
			AttemptID:     claimed.GetAttemptId(),
			Fence:         claimed.GetFence(),
			Outcome:       effect.OutcomeObserved,
			Probe:         effect.ProbeCommandCompleted,
			ObservedState: effect.StateCompleted,
			ExitStatus:    exitStatus,
			Stdout:        stdout,
			Stderr:        stderr,
		}.Digest()
		if digest != recomputed {
			t.Fatalf("evidence digest = %q, want %q recomputed from the record", digest, recomputed)
		}
	})
}

func TestTheSameCommandUnderTheSameOperationIsOneRecordedCommand(t *testing.T) {
	t.Parallel()

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		f, ready, db := commandSeam(t, database)
		host := &commandHost{answers: map[string]string{admittedLine: "stopped\n"}, failures: map[string]string{}, status: map[string]int32{}}
		executor := agentclient.Executor{Admission: emittedAdmission(t), Run: host.run}

		first := runThroughTheManager(t, ready, admittedCommand)
		deliverCommand(t, f, db, ready, executor)
		answered := answer(t, first)
		if answered.err != nil {
			t.Fatalf("run the command: %v", answered.err)
		}

		second := runThroughTheManager(t, ready, admittedCommand)
		replayed := answer(t, second)
		if replayed.err != nil {
			t.Fatalf("replay the command: %v", replayed.err)
		}
		if replayed.result != answered.result {
			t.Fatalf("replay = %+v, want the recorded answer %+v", replayed.result, answered.result)
		}
		if n := count(t, db, "SELECT count(*) FROM operation"); n != 1 {
			t.Fatalf("operations = %d, want one for one command under one operation", n)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 1 {
			t.Fatalf("attempts = %d, want the command to have run once", n)
		}
		if ran := strings.Join(host.calls, "\n"); ran != admittedLine {
			t.Fatalf("the agent ran %q, want the command run once", ran)
		}
	})
}

func TestTheManagerReportsTheAgentsRefusalAndRunsNothingAgain(t *testing.T) {
	t.Parallel()

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		f, ready, db := commandSeam(t, database)
		host := &commandHost{answers: map[string]string{}, failures: map[string]string{}, status: map[string]int32{}}
		executor := agentclient.Executor{Admission: emittedAdmission(t), Run: host.run}

		delivered := runThroughTheManager(t, ready, refusedCommand)
		deliverCommand(t, f, db, ready, executor)

		got := answer(t, delivered)
		var refused *adapter.PolicyRefusal
		if !errors.As(got.err, &refused) {
			t.Fatalf("run the command = %+v (%v), want the Agent's policy refusal", got.result, got.err)
		}
		if refused.Command != refusedCommand || refused.List != "odh-agent" {
			t.Fatalf("refusal = %+v, want the command and the agent's list named", refused)
		}
		if len(host.calls) != 0 {
			t.Fatalf("the agent ran %v, want the refused command to stay unrun", host.calls)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 1 {
			t.Fatalf("attempts = %d, want the refused command attempted once", n)
		}
		if n := count(t, db, "SELECT count(*) FROM observation WHERE satisfies_success = TRUE"); n != 0 {
			t.Fatalf("satisfying observations = %d, want none for a refusal", n)
		}
	})
}

func TestAReadOnlyCommandRunsAsTheAgentsOwnAccountWithoutSudo(t *testing.T) {
	t.Parallel()

	storetest.BothUnmigrated(t, func(t *testing.T, database storetest.Database) {
		f, ready, db := commandSeam(t, database)
		host := &commandHost{answers: map[string]string{readOnlyCommand: "odh-agent\n"}, failures: map[string]string{}, status: map[string]int32{}}
		executor := agentclient.Executor{Admission: emittedAdmission(t), Run: host.run}

		delivered := runThroughTheManager(t, ready, readOnlyCommand)
		deliverCommand(t, f, db, ready, executor)

		got := answer(t, delivered)
		if got.err != nil {
			t.Fatalf("run the read-only command: %v", got.err)
		}
		if got.result.Stdout != "odh-agent\n" || got.result.ExitCode != 0 {
			t.Fatalf("result = %+v, want the read's answer", got.result)
		}
		if ran := strings.Join(host.calls, "\n"); ran != readOnlyCommand {
			t.Fatalf("the agent ran %q, want the plain read with no sudo", ran)
		}
	})
}
