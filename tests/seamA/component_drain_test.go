package seama_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/adapter/zookeeper"
	"github.com/jayyu-asl/OpenDataHub/internal/component"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege/entry"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const drainStopVerb = "stop"

func countDrainRows(t *testing.T, db *store.DB, query string, arguments ...any) int {
	t.Helper()

	var counted int
	if err := db.SQL().QueryRowContext(context.Background(), db.Rebind(query), arguments...).Scan(&counted); err != nil {
		t.Fatalf("count the recorded rows: %v", err)
	}
	return counted
}

func probesOf(calls []drainCall, address string) []drainCall {
	probes := make([]drainCall, 0, len(calls))
	for _, call := range calls {
		if strings.HasPrefix(call.command, "/usr/bin/nc ") && strings.HasSuffix(call.command, " "+address+" "+drainPort) {
			probes = append(probes, call)
		}
	}
	return probes
}

func stopIndex(t *testing.T, calls []drainCall) int {
	t.Helper()

	found := -1
	for index, call := range calls {
		if call.command != entry.Systemctl(drainStopVerb, effect.RoleUnitName(drainRole, drainInstance)).Text() {
			continue
		}
		if found >= 0 {
			t.Fatalf("the drain withdrew the instance more than once: %v", calls)
		}
		found = index
	}
	if found < 0 {
		t.Fatalf("the drain issued no withdrawal: %v", calls)
	}
	return found
}

func assertAnswered(t *testing.T, probes []drainCall, answered bool) {
	t.Helper()

	if len(probes) == 0 {
		t.Fatal("the drain never probed the voter")
	}
	for _, probe := range probes {
		if probe.answered != answered {
			t.Fatalf("probe %q answered=%t, want answered=%t", probe.command, probe.answered, answered)
		}
	}
}

func TestAPlacedVoterDrainsThroughTheAgentIntoMaintenance(t *testing.T) {
	t.Parallel()

	bothDatabases(t, func(t *testing.T, db *store.DB, dsn string) {
		f := newDrainFixture(t, db)
		token := operatorToken(t, f.fixture)
		hostID := f.seedHost(t, token)
		f.host.stopAfterOneProbe()
		f.standInForTheHost(t)

		operationID := f.submitOperation(t, token, hostID, "zookeeper-drain-1", adapter.OperationDrain)
		report := f.runOperation(t, token, hostID, operationID)
		if state := stringField(t, report.Body, "state"); state != operationStateCompleted {
			t.Fatalf("operation state = %q, want the drain to complete (%s)", state, report.Raw)
		}
		steps := componentSteps(t, report)
		if len(steps) != 1 {
			t.Fatalf("the drain reported %d steps, want one", len(steps))
		}
		step := steps[0]
		if outcome := stringField(t, step, "outcome"); outcome != effect.OutcomeObserved {
			t.Fatalf("step outcome = %q, want the observation (%v)", outcome, step)
		}
		if probe := stringField(t, step, "probe"); probe != effect.ProbeComponentDrained {
			t.Fatalf("step probe = %q, want the drain probe", probe)
		}
		if observed := stringField(t, step, "observed_state"); observed != effect.StateDrained {
			t.Fatalf("observed state = %q, want the drained voter", observed)
		}
		if satisfies, _ := step["satisfies"].(bool); !satisfies {
			t.Fatalf("the drain does not satisfy its probe: %v", step)
		}
		if status, _ := step["exit_status"].(float64); int(status) != 0 {
			t.Fatalf("recorded stop exit status = %v, want the stop's own answer", step["exit_status"])
		}
		if stdout := stringField(t, step, "stdout"); stdout != drainStopStdout {
			t.Fatalf("recorded stop stdout = %q, want %q", stdout, drainStopStdout)
		}
		if stderr := stringField(t, step, "stderr"); stderr != drainStopStderr {
			t.Fatalf("recorded stop stderr = %q, want %q", stderr, drainStopStderr)
		}
		if digest := stringField(t, step, "evidence_digest"); !observation.DigestValid(digest) {
			t.Fatalf("evidence digest = %q, want the adapter's sha256", digest)
		}

		record := f.readOperation(t, token, hostID, operationID)
		recording := object(t, record["operation"])
		intents := componentIntents(t, recording)
		if len(intents) != 1 {
			t.Fatalf("the drain recorded %d target intents, want one", len(intents))
		}
		intent := intents[0]
		if attemptCount, _ := intent["attempt_count"].(float64); int(attemptCount) != 1 {
			t.Fatalf("the drain recorded %v attempts, want the one attempt of one operation", intent["attempt_count"])
		}
		attempts, _ := intent["attempts"].([]any)
		if len(attempts) != 1 {
			t.Fatalf("the drain recorded %d attempt rows, want one", len(attempts))
		}
		readings, _ := intent["observations"].([]any)
		if len(readings) != 1 {
			t.Fatalf("the drain recorded %d observations, want one", len(readings))
		}
		reading := object(t, readings[0])
		if status, _ := reading["exit_status"].(float64); int(status) != 0 {
			t.Fatalf("recorded observation exit status = %v, want the stop's", reading["exit_status"])
		}
		if stdout := stringField(t, reading, "stdout"); stdout != drainStopStdout {
			t.Fatalf("recorded observation stdout = %q, want the stop's", stdout)
		}
		if stderr := stringField(t, reading, "stderr"); stderr != drainStopStderr {
			t.Fatalf("recorded observation stderr = %q, want the stop's", stderr)
		}

		intentID := stringField(t, intent, "intent_id")
		if rows := countDrainRows(t, db, "SELECT count(*) FROM management_audit WHERE object_type = 'target_intent' AND object_id = ? AND action = 'intent_completed'", intentID); rows != 1 {
			t.Fatalf("the drain wrote %d completion audit rows, want one for its one attempt", rows)
		}
		if rows := countDrainRows(t, db, "SELECT count(*) FROM operation WHERE operation_id = ? AND kind = 'component_operation'", operationID); rows != 1 {
			t.Fatalf("the drain recorded %d component operations, want one", rows)
		}

		state := f.readState(t, token, hostID)
		if state.Status != http.StatusOK {
			t.Fatalf("read the placed state = %d (%s)", state.Status, state.Raw)
		}
		if placed := stringField(t, state.Body, "state"); placed != component.StateMaintenance {
			t.Fatalf("placed state = %q, want maintenance while drained", placed)
		}
		if observed := stringField(t, state.Body, "observed_state"); observed != effect.StateDrained {
			t.Fatalf("placed observed state = %q, want the drained observation", observed)
		}

		calls := f.host.snapshot()
		withdrawn := stopIndex(t, calls)
		if stop := calls[withdrawn]; stop.runAs != "" {
			t.Fatalf("the stop ran as %q, want the list's own unit control and no run-as", stop.runAs)
		}
		before, after := calls[:withdrawn], calls[withdrawn+1:]
		if len(before) != 4 {
			t.Fatalf("the drain issued %v before the withdrawal, want the configuration, the instance id and the two voters", before)
		}
		for _, address := range []string{drainFollower, drainLeader} {
			assertAnswered(t, probesOf(before, address), true)
			assertAnswered(t, probesOf(after, address), true)
		}
		if probes := probesOf(before, drainSelf); len(probes) != 0 {
			t.Fatalf("the drain probed the instance before withdrawing it: %v", probes)
		}
		selfProbes := probesOf(after, drainSelf)
		if len(selfProbes) != 2 {
			t.Fatalf("the drain probed the instance %d times after the withdrawal, want the wait for it to stop answering", len(selfProbes))
		}
		if !selfProbes[0].answered || selfProbes[1].answered {
			t.Fatalf("the instance probes after the withdrawal = %v, want one answered then one refused", selfProbes)
		}
		for _, probe := range after[len(selfProbes):] {
			if !strings.HasPrefix(probe.command, "/usr/bin/nc ") {
				t.Fatalf("the drain issued %q after the withdrawal, want the post-withdrawal quorum observation", probe.command)
			}
		}

		if ran := f.managerRoute.commands(); len(ran) != 0 {
			t.Fatalf("the drain ran %d commands through the manager's own target, want no role operation to reach it: %v", len(ran), ran)
		}
		if _, err := f.managerRoute.Run(context.Background(), []string{"/usr/bin/systemctl", "restart", effect.UnitName(drainService, drainInstance)}, nil); err == nil {
			t.Fatal("the manager's target did not fire when it was asked to run a command")
		}
		if ran := f.managerRoute.commands(); len(ran) != 1 {
			t.Fatalf("the manager's target recorded %d commands, want the one it was asked to run: %v", len(ran), ran)
		}

		if commands := countDrainRows(t, db, "SELECT count(*) FROM operation WHERE kind = 'agent_command'"); commands != len(calls) {
			t.Fatalf("the Manager recorded %d command operations for the %d commands the host ran", commands, len(calls))
		}
	})
}

func TestADrainThatCannotKeepAQuorumIsRefusedAndLeavesTheVoterAsItWas(t *testing.T) {
	t.Parallel()

	bothDatabases(t, func(t *testing.T, db *store.DB, dsn string) {
		f := newDrainFixture(t, db)
		token := operatorToken(t, f.fixture)
		hostID := f.seedHost(t, token)
		f.host.withFollowersOnly()
		f.standInForTheHost(t)

		observed := f.submitOperation(t, token, hostID, "zookeeper-observe-1", adapter.OperationObserve)
		f.runOperation(t, token, hostID, observed)
		before := f.readState(t, token, hostID)
		if before.Status != http.StatusOK {
			t.Fatalf("read the placed state = %d (%s)", before.Status, before.Raw)
		}
		if placed := stringField(t, before.Body, "state"); placed != effect.StateServing {
			t.Fatalf("placed state before the drain = %q, want the serving voter", placed)
		}

		operationID := f.submitOperation(t, token, hostID, "zookeeper-drain-refused-1", adapter.OperationDrain)
		report := f.runOperation(t, token, hostID, operationID)
		if refused := stringField(t, report.Body, "refused"); refused != zookeeper.CodeQuorumAtRisk {
			t.Fatalf("the drain was refused with %q, want %q (%s)", refused, zookeeper.CodeQuorumAtRisk, report.Raw)
		}
		steps := componentSteps(t, report)
		if len(steps) != 1 {
			t.Fatalf("the refused drain reported %d steps, want one", len(steps))
		}
		if outcome := stringField(t, steps[0], "outcome"); outcome != effect.OutcomeFailed {
			t.Fatalf("step outcome = %q, want the refusal", outcome)
		}
		if refusal := stringField(t, steps[0], "refusal"); refusal != zookeeper.CodeQuorumAtRisk {
			t.Fatalf("step refusal = %q, want %q", refusal, zookeeper.CodeQuorumAtRisk)
		}

		for _, call := range f.host.snapshot() {
			if strings.HasPrefix(call.command, entry.SystemctlPath+" "+drainStopVerb+" ") {
				t.Fatalf("the refused drain withdrew the instance anyway: %q", call.command)
			}
		}

		after := f.readState(t, token, hostID)
		if after.Status != http.StatusOK {
			t.Fatalf("read the placed state = %d (%s)", after.Status, after.Raw)
		}
		if placed := stringField(t, after.Body, "state"); placed != effect.StateServing {
			t.Fatalf("placed state after the refused drain = %q, want the voter left as it was", placed)
		}
		if observedState := stringField(t, after.Body, "observed_state"); observedState != effect.StateServing {
			t.Fatalf("placed observed state after the refused drain = %q, want the serving observation", observedState)
		}
		if recorded := stringField(t, after.Body, "operation_id"); recorded != observed {
			t.Fatalf("placed state was rewritten by the refused drain: operation %q, want %q", recorded, observed)
		}

		if ran := f.managerRoute.commands(); len(ran) != 0 {
			t.Fatalf("the refused drain ran %d commands through the manager's own target, want none: %v", len(ran), ran)
		}
	})
}
