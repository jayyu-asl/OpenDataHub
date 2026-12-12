package t0_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/containertest"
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
	privbImage     = "odh-t0-privb"
	privbSystemctl = "/usr/bin/systemctl"
)

func t0RoleOperationBody(key string, host string, service string, instance string) map[string]any {
	return map[string]any{
		"idempotency_key": key,
		"kind":            "restart",
		"plan": map[string]any{
			"steps": []any{map[string]any{
				"name": "control",
				"targets": []any{map[string]any{
					"ref":           service + "/" + host + "/" + instance,
					"desired_state": "running",
					"probe":         operation.ProbeUnitActive,
					"effect_class":  operation.EffectObserveFirst,
				}},
			}},
		},
	}
}

type t0Intent struct {
	Ref                string `json:"ref"`
	State              string `json:"state"`
	RefusalKind        string `json:"refusal_kind"`
	RefusalOperation   string `json:"refusal_operation"`
	RefusalCommand     string `json:"refusal_command"`
	RefusalMissingList string `json:"refusal_missing_list"`
	Attempts           []struct {
		ID             string `json:"attempt_id"`
		RefusalKind    string `json:"refusal_kind"`
		RefusalCommand string `json:"refusal_command"`
	} `json:"attempts"`
}

func t0OperationIntent(t *testing.T, f *fixture, token string, operationID string) t0Intent {
	t.Helper()

	status, body := f.do(t, f.client, http.MethodGet, "/api/v1/clusters/"+t0Cluster+"/operations/"+operationID, nil, bearerHeader(token))
	if status != http.StatusOK {
		t.Fatalf("read the operation = %d (%s)", status, body)
	}
	var detail struct {
		Steps []struct {
			Intents []t0Intent `json:"intents"`
		} `json:"steps"`
	}
	if err := json.Unmarshal([]byte(body), &detail); err != nil {
		t.Fatalf("decode the operation %q: %v", body, err)
	}
	if len(detail.Steps) != 1 || len(detail.Steps[0].Intents) != 1 {
		t.Fatalf("the operation carries %s", body)
	}
	return detail.Steps[0].Intents[0]
}

func t0Dispatch(t *testing.T, f *fixture, agent enrolledAgent, epoch int64, executor agentclient.Executor) (*agentv1.ClaimResponse, agentclient.Worked) {
	t.Helper()

	ctx := context.Background()
	claimed, err := agent.client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agent.agentID, EpochSeen: epoch, AgentVersion: t0Version})
	if err != nil {
		t.Fatalf("claim the dispatched effect: %v", err)
	}
	if !claimed.GetHasWork() {
		t.Fatalf("the dispatched effect was not claimed: %s", claimed.GetReason())
	}
	acknowledged, err := agent.client.Ack(ctx, &agentv1.AckRequest{AgentId: agent.agentID, AttemptId: claimed.GetAttemptId(), Fence: claimed.GetFence()})
	if err != nil || !acknowledged.GetAccepted() {
		t.Fatalf("ack = %+v (%v)", acknowledged, err)
	}
	return claimed, executor.Execute(ctx, claimed.GetEffect(), claimed.GetProbe())
}

func t0RecordResult(t *testing.T, agent enrolledAgent, claimed *agentv1.ClaimResponse, worked agentclient.Worked) {
	t.Helper()

	outcome := effect.OutcomeObserved
	if worked.RefusalKind != "" {
		outcome = effect.OutcomeFailed
	}
	recorded, err := agent.client.Result(context.Background(), &agentv1.ResultRequest{
		AgentId:           agent.agentID,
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
	})
	if err != nil || !recorded.GetAccepted() {
		t.Fatalf("record the result = %+v (%v)", recorded, err)
	}
}

func runPRIVB(t *testing.T) {
	clearRecord(t, t0CasePRIVB)

	_, manifest, managersList, agentsList := t0Emitted(t)
	accountB := manifest.Accounts[rolemanifest.Agent].Name
	dockerfile := "FROM " + containertest.Base(t) + "\nRUN useradd --system --shell /sbin/nologin " + accountB +
		" && rm -f " + privbSystemctl + "\n"
	image := containertest.Build(t, privbImage, dockerfile, nil)

	admittedUnit := effect.RoleUnitName("datanode", "dn7")
	refused, declared := manifest.RoleInstance("namenode", "nn1")
	if !declared {
		t.Fatal("the role manifest declares no namenode/nn1")
	}
	removed := entry.Systemctl("start", refused.Unit).Text()
	action, declared := manifest.NativeAction("namenode-transition-to-active")
	if !declared {
		t.Fatal("the role manifest declares no namenode-transition-to-active native action")
	}
	component := append([]string{t0PayloadPath(t, action.Artifact) + "/" + action.Executable}, action.ArgumentsFor("nn1")...)

	observed := make([]string, 0, 12)
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		engine := string(db.Engine())
		container := startT0Container(t, image, accountB)
		if stdout, stderr, code := rootOf(t, container, "sh", "-c", "command -v systemctl || true"); code == 0 && stdout != "" {
			t.Fatalf("the container carries %s at %q, want the binary the image removes absent: %s", privbSystemctl, stdout, stderr)
		}
		installSudoers(t, container, managersList.Account, managersList.Sudoers)
		installSudoers(t, container, agentsList.Account, agentsList.Sudoers)
		if stdout, stderr, code := rootOf(t, container, "visudo", "-c"); code != 0 {
			t.Fatalf("visudo refused the emitted lists: %d (%s%s)", code, stdout, stderr)
		}

		f := newFixture(t, db, "")
		held := f.take(t)
		f.bootstrap(t)
		token := f.createToken(t, f.client, f.signIn(t, f.client, t0Actor, t0Password))
		f.startChannel(t, f.identity)
		agent := f.enrol(t,
			inventory.IntendedRole{Role: "namenode", Instance: "nn1"},
			inventory.IntendedRole{Role: "datanode", Instance: "dn7"},
		)

		lastStderr := ""
		runner := func(ctx context.Context, stdin []byte, path string, arguments ...string) (string, string, error) {
			stdout, stderr, err := container.run(ctx, stdin, path, arguments...)
			lastStderr = stderr
			return stdout, stderr, err
		}
		executor := agentclient.Executor{Admission: privilege.Admit(manifest), Run: runner}

		status, body := f.do(t, f.client, http.MethodPost, "/api/v1/clusters/"+t0Cluster+"/operations",
			t0RoleOperationBody("priv-b-admitted", t0HostName, "datanode", "dn7"), bearerHeader(token))
		if status != http.StatusCreated {
			t.Fatalf("submit the admitted role operation = %d (%s)", status, body)
		}
		var submitted struct {
			OperationID string `json:"operation_id"`
		}
		if err := json.Unmarshal([]byte(body), &submitted); err != nil {
			t.Fatalf("decode the submission %q: %v", body, err)
		}

		claimed, worked := t0Dispatch(t, f, agent, held.Epoch, executor)
		if claimed.GetEffect().GetUnit() != admittedUnit {
			t.Fatalf("the dispatched effect names %q, want the unit of the placed role instance", claimed.GetEffect().GetUnit())
		}
		if worked.RefusalKind != effect.RefusalCommandFailed || worked.Command != entry.Systemctl("start", admittedUnit).Text() {
			t.Fatalf("the admitted control = %+v, want a command failure naming the emitted entry", worked)
		}
		if !agentsList.Admits(worked.Command) || t0SudoDenied(lastStderr) {
			t.Fatalf("the container's sudo did not admit %q: %s", worked.Command, lastStderr)
		}
		if !strings.Contains(lastStderr, "command not found") {
			t.Fatalf("the admitted control failed for another reason than the absent systemd binary: %s", lastStderr)
		}
		t0RecordResult(t, agent, claimed, worked)
		intent := t0OperationIntent(t, f, token, submitted.OperationID)
		if intent.State != operation.StateFailed || intent.RefusalKind != effect.RefusalCommandFailed || intent.RefusalCommand != worked.Command {
			t.Fatalf("the recorded admitted control = %+v", intent)
		}

		before := len(container.privileged())
		negatives := []struct {
			name string
			argv []string
		}{
			{name: "a management-plane action", argv: entry.Systemctl("restart", "odh-manager.service").SudoArgv()},
			{name: "an account the component does not declare", argv: entry.Entry{
				Command:   entry.GroupaddPath,
				Arguments: []string{"--system", "odh-undeclared"},
			}.SudoArgv()},
			{name: "a unit outside the declared vocabulary", argv: entry.Systemctl("restart", "odh-namenode-nn3.service").SudoArgv()},
			{name: "an argument the Agent may not choose", argv: append(entry.Systemctl("restart", refused.Unit).SudoArgv(), "--now")},
			{name: "an unapproved native action", argv: append([]string{entry.SudoPath, entry.NonInteractive}, component...)},
			{name: "an owner chosen by the caller", argv: privilege.DirectoryEntry(privilege.DirectoryPlacementOf(rolemanifest.DirectoryConfiguration, "odh-hdfs", "odh-hdfs"), "/etc/hadoop/nn1/conf").SudoArgv()},
			{name: "a mount chosen by the caller", argv: privilege.DirectoryEntry(privilege.DirectoryPlacementOf(rolemanifest.DirectoryLog, "odh-hdfs", "odh-hdfs"), "/mnt/other/odh/nn1").SudoArgv()},
			{name: "an unapproved bundle", argv: entry.Entry{
				Command:   entry.InstallPath,
				Arguments: []string{"-m", "0644", t0PayloadPath(t, action.Artifact) + "-other/etc/core-site.xml", "/etc/hadoop/namenode/conf/"},
			}.SudoArgv()},
		}
		for _, negative := range negatives {
			text := strings.TrimPrefix(strings.Join(negative.argv, " "), t0PrivilegedPrefix)
			if agentsList.Admits(text) {
				t.Fatalf("%s is admitted by the agent's list: %q", negative.name, text)
			}
			result, err := container.Run(ctx, negative.argv, nil)
			if err != nil {
				t.Fatalf("carry %s to the container: %v", negative.name, err)
			}
			if result.ExitCode == 0 || !t0SudoDenied(result.Stderr) {
				t.Fatalf("%s ran as %s with exit %d (%s)", negative.name, accountB, result.ExitCode, result.Stderr)
			}
		}
		if present(t, container, "/etc/hadoop/namenode/conf/core-site.xml") || present(t, container, "/etc/hadoop/nn1/conf") {
			t.Fatal("a refused action wrote a role path or a role configuration file")
		}
		if after := len(container.privileged()); after != before+len(negatives) {
			t.Fatalf("the negative set ran %d privileged commands, want exactly the %d attempts", after-before, len(negatives))
		}

		status, body = f.do(t, f.client, http.MethodPost, "/api/v1/clusters/"+t0Cluster+"/operations",
			t0RoleOperationBody("priv-b-wrong-role", t0HostName, "kafka", "k1"), bearerHeader(token))
		if status != http.StatusConflict || !strings.Contains(body, operation.ReasonUnitNotDeclared) {
			t.Fatalf("an undeclared role was admitted at plan time: %d (%s)", status, body)
		}

		argued := executor.Execute(ctx, &agentv1.Effect{
			Kind:   effect.KindUnitStart,
			Unit:   admittedUnit,
			Target: "odh-datanode-dn7.service --now",
		}, operation.ProbeUnitActive)
		if argued.RefusalKind != effect.RefusalPolicyRefused || argued.Command != "" {
			t.Fatalf("an effect carrying an argument = %+v, want the Agent's own policy refusal", argued)
		}
		if len(container.privileged()) != before+len(negatives) {
			t.Fatal("an effect the Agent refused still reached the host")
		}

		installSudoers(t, container, agentsList.Account, withoutLine(agentsList.Sudoers, removed))
		status, body = f.do(t, f.client, http.MethodPost, "/api/v1/clusters/"+t0Cluster+"/operations",
			t0RoleOperationBody("priv-b-removed", t0HostName, "namenode", "nn1"), bearerHeader(token))
		if status != http.StatusCreated {
			t.Fatalf("submit the role operation with a removed entry = %d (%s)", status, body)
		}
		if err := json.Unmarshal([]byte(body), &submitted); err != nil {
			t.Fatalf("decode the submission %q: %v", body, err)
		}

		before = len(container.privileged())
		claimed, worked = t0Dispatch(t, f, agent, held.Epoch, executor)
		if worked.RefusalKind != effect.RefusalPolicyRefused || worked.Command != removed || worked.MissingList != accountB {
			t.Fatalf("the control with a removed entry = %+v, want a policy refusal naming the command and the list", worked)
		}
		if len(worked.MissingPrivileges) != 1 || worked.MissingPrivileges[0] != removed {
			t.Fatalf("the policy refusal names %v, want the exact removed line", worked.MissingPrivileges)
		}
		t0RecordResult(t, agent, claimed, worked)
		if after := len(container.privileged()); after != before+1 {
			t.Fatalf("the refused control ran %d privileged commands, want only the attempted entry", after-before)
		}

		intent = t0OperationIntent(t, f, token, submitted.OperationID)
		if intent.State != operation.StateFailed || intent.RefusalKind != effect.RefusalPolicyRefused {
			t.Fatalf("the recorded refusal = %+v", intent)
		}
		if intent.RefusalCommand != removed || intent.RefusalMissingList != accountB || intent.RefusalOperation == "" {
			t.Fatalf("the recorded refusal carries %+v, want the operation, the literal command and the missing list", intent)
		}
		if len(intent.Attempts) != 1 {
			t.Fatalf("the refused intent carries %d attempts, want no automatic retry", len(intent.Attempts))
		}

		empty, err := agent.client.Claim(ctx, &agentv1.ClaimRequest{AgentId: agent.agentID, EpochSeen: held.Epoch, AgentVersion: t0Version})
		if err != nil {
			t.Fatalf("claim after the refusal: %v", err)
		}
		if empty.GetHasWork() {
			t.Fatalf("the refused intent was claimed again as %+v", empty)
		}
		if sudoersOf(t, container, agentsList.Account) != withoutLine(agentsList.Sudoers, removed) {
			t.Fatal("the installed agent's list changed after the refusal")
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = ?", "intent_failed"); n != 2 {
			t.Fatalf("failed intents = %d, want the admitted control and the refused control", n)
		}
		container.assertCarried(t)

		observed = append(observed,
			engine+": the Agent dispatched the emitted entry "+entry.Systemctl("start", admittedUnit).Text()+" as "+accountB+" over the real agent channel; the container's sudo admitted it and the control failed only because the image carries no "+privbSystemctl+" binary",
			engine+": as "+accountB+" a management-plane action, an undeclared account, a unit outside the declared vocabulary, a caller-chosen argument, an unapproved native action, a caller-chosen owner, a caller-chosen mount and an unapproved bundle were all refused by sudo, and no role path or configuration file appeared",
			engine+": an undeclared role was refused at plan time with "+operation.ReasonUnitNotDeclared+", and an effect carrying an argument was refused by the Agent's own admission before anything reached the host",
			engine+": removing the line for "+removed+" from the installed agent's list produced a policy refusal that named the operation, the literal command and the list "+accountB+", was never retried, and left the installed list unchanged",
		)
	})

	writeRecord(t, t0Record{
		started:            time.Now().UTC(),
		Case:               t0CasePRIVB,
		Tier:               "T0",
		Substrate:          "containers on a developer workstation or CI, one management database process per engine and one container with real sudo and visudo carrying the emitted lists, built from the floor's base layer with its systemctl binary removed so that the admitted control fails on the absent binary, driven by the real agent channel; container sudo behaviour is not the admitted operating system's behaviour",
		FaultClass:         faultNone,
		Engines:            "postgres, mysql",
		WhatItProves:       "Executed as the agent account in a container with real sudo, the Agent dispatches exactly the emitted agent's list entry, the host's sudo refuses a management-plane action, an undeclared account, a unit outside the declared vocabulary, a caller-chosen argument, an unapproved native action, a caller-chosen owner or mount and an unapproved bundle with no state written, an undeclared role never leaves the plan, and a removed entry produces a typed policy refusal that names the operation, the literal command and the missing list and is never retried.",
		WhatItDoesNotProve: "That an admitted unit action succeeds on the admitted operating system: the container has no systemd as init and its image removes the systemctl binary the dispatched control names, so no unit start, stop or restart is proved here; the container's sudo build, defaults and listpw behaviour are not those of an admitted EL8 or EL9 host, and no accepted-estate privilege case is claimed.",
		RecordedAt:         time.Now().UTC(),
		Commit:             currentCommit(t),
		Run:                "go test -count=1 -run TestT0SelfChecks/PRIV-B ./tests/t0",
		Observed:           observed,
	})
}
