package seama_test

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	agentv1 "github.com/jayyu-asl/OpenDataHub/contracts/agent/v1"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/agentclient"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

func assertStep(t *testing.T, report apiResponse, probe, observed string, satisfies bool) map[string]any {
	t.Helper()

	steps := componentSteps(t, report)
	if len(steps) != 1 {
		t.Fatalf("the operation reported %d steps, want one", len(steps))
	}
	step := steps[0]
	if got := stringField(t, step, "probe"); got != probe {
		t.Fatalf("step probe = %q, want %q (%s)", got, probe, report.Raw)
	}
	if got := stringField(t, step, "observed_state"); got != observed {
		t.Fatalf("observed state = %q, want %q (%s)", got, observed, report.Raw)
	}
	if got, _ := step["satisfies"].(bool); got != satisfies {
		t.Fatalf("step satisfies = %t, want %t (%s)", got, satisfies, report.Raw)
	}
	if digest := stringField(t, step, "evidence_digest"); !observation.DigestValid(digest) {
		t.Fatalf("evidence digest = %q, want a sha256 hex digest", digest)
	}
	return step
}

func TestInstallObserveAdoptAndOffboardRunThroughTheAgentOnBothEngines(t *testing.T) {
	t.Parallel()

	bothDatabases(t, func(t *testing.T, db *store.DB, dsn string) {
		f := newOpsFixture(t, db)
		token := operatorToken(t, f.fixture)
		hostID := f.seedHost(t, token)
		f.agent.serve(t)

		firstInstall := f.submitOperation(t, token, hostID, "ops-install-1", adapter.OperationInstall)
		installed := f.runOperation(t, token, hostID, firstInstall)
		if steps, _ := installed.Body["steps"].([]any); len(steps) == 0 {
			t.Fatalf("the install run claimed no step: %s; the record is %v", installed.Raw, f.readOperation(t, token, hostID, firstInstall))
		}
		if state := stringField(t, installed.Body, "state"); state != operationStateCompleted {
			t.Fatalf("the install state = %q, want completed (%s)", state, installed.Raw)
		}
		assertStep(t, installed, effect.ProbeComponentInstalled, effect.StateInstalled, true)

		secondInstall := f.submitOperation(t, token, hostID, "ops-install-2", adapter.OperationInstall)
		again := f.runOperation(t, token, hostID, secondInstall)
		if state := stringField(t, again.Body, "state"); state != operationStateCompleted {
			t.Fatalf("the second install state = %q, want completed (%s)", state, again.Raw)
		}
		assertStep(t, again, effect.ProbeComponentInstalled, effect.StateUnchanged, true)
		second := f.readOperation(t, token, hostID, secondInstall)
		intents := componentIntents(t, object(t, second["operation"]))
		readings, _ := intents[0]["observations"].([]any)
		if len(readings) != 1 {
			t.Fatalf("the second install recorded %d observations, want one", len(readings))
		}
		if observed := stringField(t, object(t, readings[0]), "observed_state"); observed != effect.StateUnchanged {
			t.Fatalf("the second install recorded the observation %q, want unchanged", observed)
		}

		f.host.start()
		observe := f.submitOperation(t, token, hostID, "ops-observe-1", adapter.OperationObserve)
		serving := f.runOperation(t, token, hostID, observe)
		if steps, _ := serving.Body["steps"].([]any); len(steps) == 0 {
			t.Fatalf("the observe run claimed no step: %s; the record is %v", serving.Raw, f.readOperation(t, token, hostID, observe))
		}
		assertStep(t, serving, effect.ProbeComponentServing, effect.StateServing, true)

		adopted := f.runOperation(t, token, hostID, f.submitOperation(t, token, hostID, "ops-adopt-1", adapter.OperationAdopt))
		assertStep(t, adopted, effect.ProbeComponentServing, effect.StateServing, true)

		f.host.stopServing()
		stopped := f.runOperation(t, token, hostID, f.submitOperation(t, token, hostID, "ops-observe-2", adapter.OperationObserve))
		steps := componentSteps(t, stopped)
		if len(steps) == 0 {
			t.Fatalf("the stopped observe reported no step (%s)", stopped.Raw)
		}
		for _, step := range steps {
			if observed := stringField(t, step, "observed_state"); observed != effect.StateStopped {
				t.Fatalf("the stopped instance observed as %q, want stopped (%s)", observed, stopped.Raw)
			}
			if satisfies, _ := step["satisfies"].(bool); satisfies {
				t.Fatalf("the stopped instance satisfied the serving probe (%s)", stopped.Raw)
			}
		}

		offboard := f.submitOperation(t, token, hostID, "ops-offboard-1", adapter.OperationOffboard)
		offboarded := f.runOperation(t, token, hostID, offboard)
		if steps, _ := offboarded.Body["steps"].([]any); len(steps) == 0 {
			t.Fatalf("the offboard run claimed no step: %s; the record is %v", offboarded.Raw, f.readOperation(t, token, hostID, offboard))
		}
		if state := stringField(t, offboarded.Body, "state"); state != operationStateCompleted {
			t.Fatalf("the offboard state = %q, want completed (%s)", state, offboarded.Raw)
		}
		assertStep(t, offboarded, effect.ProbeComponentInstalled, effect.StateAbsent, true)

		for _, command := range []string{
			"/usr/bin/test -x " + f.payload + "/bin/zkServer.sh",
			"/usr/bin/stat -c %a %U %G " + opsConfigDir,
			"/usr/bin/cat " + opsConfigPath,
			"/usr/bin/nc -w 3 " + opsSelf + " " + opsPort,
		} {
			account, ran := f.accountOf(command)
			if !ran {
				t.Fatalf("the Agent never ran %q: %v", command, f.calls())
			}
			if account != opsAgentAccount {
				t.Fatalf("%q ran as %q, want the Agent's own account %q", command, account, opsAgentAccount)
			}
		}
		for _, command := range []string{
			"/usr/bin/install -d -m 0755 -o root -g root " + opsConfigDir,
			"/usr/bin/install -d -m 0750 -o " + opsAccount + " -g " + opsAccount + " " + opsLogDir,
		} {
			account, ran := f.accountOf(command)
			if !ran {
				t.Fatalf("the Agent never ran %q: %v", command, f.calls())
			}
			if account != "root" {
				t.Fatalf("%q ran as %q, want the list's root entry", command, account)
			}
		}
		stop := entry.Systemctl("stop", effect.RoleUnitName(opsRole, opsInstance)).Text()
		account, ran := f.accountOf(stop)
		if !ran {
			t.Fatalf("the offboard never withdrew the instance: %v", f.calls())
		}
		if account != "root" {
			t.Fatalf("the withdrawal ran as %q, want the list's own unit control", account)
		}
		f.agent.requireServed(t)
	})
}

func TestTheNativeSetQuotaActionRunsThroughTheAgentAndReportsTheEnsemblesAnswer(t *testing.T) {
	t.Parallel()

	bothDatabases(t, func(t *testing.T, db *store.DB, dsn string) {
		f := newOpsFixture(t, db)
		token := operatorToken(t, f.fixture)
		hostID := f.seedHost(t, token)
		f.agent.serve(t)

		f.runOperation(t, token, hostID, f.submitOperation(t, token, hostID, "ops-action-install-1", adapter.OperationInstall))
		f.host.start()

		operationID := f.submitAction(t, token, hostID, "ops-action-1", "zookeeper-setquota")
		report := f.runOperation(t, token, hostID, operationID)
		if state := stringField(t, report.Body, "state"); state != operationStateCompleted {
			t.Fatalf("the action state = %q, want completed (%s)", state, report.Raw)
		}
		step := assertStep(t, report, effect.ProbeActuatorResult, effect.StateActive, true)
		if unit := stringField(t, step, "actuator_unit"); unit != opsActuator {
			t.Fatalf("actuator unit = %q, want %q", unit, opsActuator)
		}
		if state := stringField(t, step, "actuator_state"); state != effect.StateActive {
			t.Fatalf("actuator state = %q, want the unit's own result", state)
		}
		if status, _ := step["exit_status"].(float64); int(status) != 0 {
			t.Fatalf("recorded exit status = %v, want the readback's", step["exit_status"])
		}
		if stdout := stringField(t, step, "stdout"); !strings.Contains(stdout, "count="+opsQuota) {
			t.Fatalf("recorded stdout = %q, want the ensemble's listquota answer", stdout)
		}
		if stderr := stringField(t, step, "stderr"); stderr != "" {
			t.Fatalf("recorded stderr = %q, want the readback's", stderr)
		}
		if digest := stringField(t, step, "command_digest"); !observation.DigestValid(digest) {
			t.Fatalf("command digest = %q, want a sha256 hex digest", digest)
		}

		record := f.readOperation(t, token, hostID, operationID)
		intents := componentIntents(t, object(t, record["operation"]))
		if len(intents) != 1 {
			t.Fatalf("the action recorded %d target intents, want one", len(intents))
		}
		readings, _ := intents[0]["observations"].([]any)
		if len(readings) != 1 {
			t.Fatalf("the action recorded %d observations, want one", len(readings))
		}
		reading := object(t, readings[0])
		if stdout := stringField(t, reading, "stdout"); !strings.Contains(stdout, "count="+opsQuota) {
			t.Fatalf("recorded observation stdout = %q, want the component's own answer", stdout)
		}
		if status, _ := reading["exit_status"].(float64); int(status) != 0 {
			t.Fatalf("recorded observation exit status = %v, want the readback's", reading["exit_status"])
		}
		if held := f.host.quotaHeld(); held != opsQuota {
			t.Fatalf("the ensemble holds quota %q, want %q", held, opsQuota)
		}

		if account, ran := f.accountOf(f.unitStart); !ran || account != "root" {
			t.Fatalf("the actuation ran as %q (ran=%t), want the list's root actuator control: %v", account, ran, f.calls())
		}
		readback := strings.Join(f.readback, " ")
		if account, ran := f.accountOf(readback); !ran || account != opsAccount {
			t.Fatalf("the readback ran as %q (ran=%t), want the run-as entry's %q: %v", account, ran, opsAccount, f.calls())
		}
		if f.ran(f.payload + "/bin/zkCli.sh -server 127.0.0.1:2181 setquota") {
			t.Fatalf("the Agent ran the actuator's command directly: %v", f.calls())
		}
		if runs := f.unitRuns(); len(runs) != 1 || !strings.Contains(runs[0], "setquota -n "+opsQuota+" /zookeeper") {
			t.Fatalf("the actuator unit ran %v, want the declared setquota", runs)
		}
		f.agent.requireServed(t)

		action := object(t, record["action"])
		digest := stringField(t, action, "command_digest")
		if unit := stringField(t, action, "unit"); unit != opsActuator {
			t.Fatalf("the operation record names the unit %q, want %q", unit, opsActuator)
		}
		route := f.readCommand(t, token, hostID, operationID)
		if route.Status != http.StatusOK {
			t.Fatalf("read the literal command = %d (%s)", route.Status, route.Raw)
		}
		execStart := stringField(t, route.Body, "exec_start")
		if want := "{payload}/bin/zkCli.sh -server 127.0.0.1:2181 setquota -n " + opsQuota + " /zookeeper"; execStart != want {
			t.Fatalf("revealed command = %q, want the declared literal %q", execStart, want)
		}
		if revealed := stringField(t, route.Body, "command_digest"); revealed != digest {
			t.Fatalf("revealed digest = %q, want the recorded %q", revealed, digest)
		}
		if recomputed := sha256Of(execStart); recomputed != digest {
			t.Fatalf("recorded digest = %q, want sha256(%q) = %q", digest, execStart, recomputed)
		}

		if response := f.do(t, newClient(t), http.MethodGet, opsCommandPath(hostID, operationID), nil, nil); response.Status != http.StatusUnauthorized {
			t.Fatalf("an unauthenticated command read = %d, want 401 (%s)", response.Status, response.Raw)
		}

		installID := f.submitOperation(t, token, hostID, "ops-action-install-2", adapter.OperationInstall)
		if response := f.readCommand(t, token, hostID, installID); response.Status == http.StatusOK {
			t.Fatalf("a lifecycle operation revealed a literal command: %s", response.Raw)
		}
	})
}

func TestAnArgumentVectorNoAgentListEntryAdmitsIsRefused(t *testing.T) {
	t.Parallel()

	declared := opsDeclared(t)

	granted, admitted := declared.admission.Command(strings.Fields(declared.unitStart))
	if !admitted {
		t.Fatalf("the actuator-unit control %q is not admitted", declared.unitStart)
	}
	if granted.Entry.RunAs != "" {
		t.Fatalf("the actuator control runs as %q, want the list's root entry", granted.Entry.RunAs)
	}
	readback, admitted := declared.admission.Command(declared.readback)
	if !admitted {
		t.Fatalf("the readback %q is not admitted", strings.Join(declared.readback, " "))
	}
	if readback.Entry.RunAs != opsAccount {
		t.Fatalf("the readback runs as %q, want the run-as entry's %q", readback.Entry.RunAs, opsAccount)
	}
	if command, admitted := declared.admission.Command(declared.setQuota); admitted {
		t.Fatalf("the direct actuator command was admitted through %q", command.Entry.Text())
	}

	host := newOpsHost()
	executor := agentclient.Executor{Admission: declared.admission, Run: host.run}
	worked := executor.Execute(context.Background(), &agentv1.Effect{
		Kind: effect.KindRunCommand,
		Argv: declared.setQuota,
	}, effect.ProbeCommandCompleted)
	if worked.RefusalKind != effect.RefusalPolicyRefused {
		t.Fatalf("the direct actuator command = %+v, want a policy refusal", worked)
	}
	if worked.Command != strings.Join(declared.setQuota, " ") || worked.MissingList != opsAgentAccount {
		t.Fatalf("refusal = %+v, want the command and the agent's list named", worked)
	}
	if calls := host.calls; len(calls) != 0 {
		t.Fatalf("the Agent ran the unadmitted command: %v", calls)
	}
}

func TestTheAgentHoldsNoComponentPrincipalKeytabOrCertificate(t *testing.T) {
	t.Parallel()

	list, err := os.ReadFile("../../contracts/privilege/golden/etc/sudoers.d/odh-agent")
	if err != nil {
		t.Fatalf("read the emitted agent list: %v", err)
	}
	readback := "odh-agent ALL=(" + opsAccount + ") NOPASSWD: /opt/odh/bundles/zookeeper-3.10.0/bin/zkCli.sh -server 127.0.0.1\\:2181 listquota /zookeeper"
	if !strings.Contains(string(list), readback) {
		t.Fatalf("the emitted agent list carries no readback entry %q", readback)
	}
	for _, line := range strings.Split(string(list), "\n") {
		for _, material := range []string{"keytab", "certificate", ".pem", ".crt", ".key"} {
			if strings.Contains(strings.ToLower(line), material) {
				t.Fatalf("the emitted agent list entry %q carries %q", line, material)
			}
		}
	}

	for _, document := range []string{
		"../../contracts/roles/starter-set.json",
		"../../contracts/definitions/zookeeper.json",
	} {
		body, err := os.ReadFile(document)
		if err != nil {
			t.Fatalf("read the placed document %s: %v", document, err)
		}
		for _, line := range strings.Split(string(body), "\n") {
			if !strings.Contains(line, "zookeeper") {
				continue
			}
			for _, material := range []string{"keytab", "certificate", ".pem", ".crt", ".key", "passphrase", "kerberos"} {
				if strings.Contains(strings.ToLower(line), material) {
					t.Fatalf("%s line %q carries %q", document, strings.TrimSpace(line), material)
				}
			}
		}
	}
}
