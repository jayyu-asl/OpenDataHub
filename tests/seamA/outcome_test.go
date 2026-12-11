package seama_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const outcomeAgentID = "agent-outcome"

func clusterCancelPath(cluster string, operationID string) string {
	return clusterOperationPath(cluster, operationID) + "/cancel"
}

func clusterDecisionPath(cluster string, operationID string, intentID string) string {
	return clusterOperationPath(cluster, operationID) + "/intents/" + intentID + "/decision"
}

func outcomePlan(effectClass string) map[string]any {
	return map[string]any{
		"steps": []any{
			map[string]any{
				"name": "start-datanode",
				"targets": []any{
					operationTarget("datanode/"+operationHostA+"/dn7", "running", operation.ProbeUnitActive, effectClass),
				},
			},
		},
	}
}

func dependentPlan() map[string]any {
	return map[string]any{
		"steps": []any{
			map[string]any{
				"name": "stop-datanode",
				"targets": []any{
					operationTarget("datanode/"+operationHostA+"/dn7", "stopped", operation.ProbeUnitInactive, operation.EffectObserveFirst),
				},
			},
			map[string]any{
				"name":       "start-nodemanager",
				"depends_on": []any{"stop-datanode"},
				"targets": []any{
					operationTarget("nodemanager/"+operationHostB+"/nm1", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
				},
			},
			map[string]any{
				"name":       "verify-metastore",
				"depends_on": []any{"start-nodemanager"},
				"targets": []any{
					operationTarget("hive-metastore/"+operationHostB+"/hms1", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
				},
			},
			map[string]any{
				"name": "restart-namenode",
				"targets": []any{
					operationTarget("namenode/"+operationHostC+"/nn1", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
				},
			},
		},
	}
}

func claimFor(t *testing.T, f *fixture, host string) attempt.Claimed {
	t.Helper()

	claimed, err := f.attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: outcomeAgentID, Host: host})
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	return claimed
}

func acknowledge(t *testing.T, f *fixture, claimed attempt.Claimed) {
	t.Helper()

	decision, err := f.attempts.Ack(context.Background(), outcomeAgentID, claimed.AttemptID, claimed.Fence)
	if err != nil {
		t.Fatalf("ack: %v", err)
	}
	if !decision.Accepted {
		t.Fatalf("ack = %+v, want accepted", decision)
	}
}

func report(t *testing.T, f *fixture, claimed attempt.Claimed, input attempt.ResultInput) attempt.Decision {
	t.Helper()

	input.AgentID = outcomeAgentID
	input.AttemptID = claimed.AttemptID
	input.Fence = claimed.Fence
	decision, err := f.attempts.Result(context.Background(), input)
	if err != nil {
		t.Fatalf("result: %v", err)
	}
	return decision
}

func observed(probe string, state string) attempt.ResultInput {
	return attempt.ResultInput{Outcome: effect.OutcomeObserved, Probe: probe, ObservedState: state}
}

func releaseLease(t *testing.T, db *store.DB, intentID string) {
	t.Helper()

	var query string
	if db.Engine() == store.EnginePostgres {
		query = "UPDATE target_intent SET lease_expires_at = CURRENT_TIMESTAMP(6) - INTERVAL '5 minutes' WHERE intent_id = ?"
	} else {
		query = "UPDATE target_intent SET lease_expires_at = DATE_SUB(CURRENT_TIMESTAMP(6), INTERVAL 5 MINUTE) WHERE intent_id = ?"
	}
	if _, err := db.SQL().ExecContext(context.Background(), db.Rebind(query), intentID); err != nil {
		t.Fatalf("release the attempt lease: %v", err)
	}
}

func intentRecord(t *testing.T, db *store.DB, intentID string) (string, int64) {
	t.Helper()

	var state string
	var fence int64
	query := db.Rebind("SELECT state, fence FROM target_intent WHERE intent_id = ?")
	if err := db.SQL().QueryRowContext(context.Background(), query, intentID).Scan(&state, &fence); err != nil {
		t.Fatalf("read the target intent: %v", err)
	}
	return state, fence
}

func viewIntent(t *testing.T, detail apiResponse, step int, intent int) map[string]any {
	t.Helper()

	steps := items(t, detail.Body["steps"])
	if len(steps) <= step {
		t.Fatalf("the operation carries %d steps, want step %d: %s", len(steps), step, detail.Raw)
	}
	intents := items(t, object(t, steps[step])["intents"])
	if len(intents) <= intent {
		t.Fatalf("step %d carries %d intents, want intent %d", step, len(intents), intent)
	}
	return object(t, intents[intent])
}

func TestCancelKeepsARunningOperationOpenUntilAStopIsObserved(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-cancel-observed", outcomePlan(operation.EffectObserveFirst)))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := field(t, submitted, "operation_id")

		claimed := claimFor(t, f, operationHostA)
		if !claimed.HasWork {
			t.Fatal("the claim received no work")
		}
		acknowledge(t, f, claimed)

		cancelled := f.do(t, newClient(t), http.MethodPost, clusterCancelPath(clusterA, operationID), nil, bearer(token))
		if cancelled.Status != http.StatusOK {
			t.Fatalf("cancel status = %d (%s)", cancelled.Status, cancelled.Raw)
		}
		if field(t, cancelled, "state") != operation.StateCancelling {
			t.Fatalf("operation state = %v, want cancelling", cancelled.Body["state"])
		}
		intentID := field(t, apiResponse{Body: viewIntent(t, cancelled, 0, 0), Raw: cancelled.Raw}, "intent_id")
		if state := viewIntent(t, cancelled, 0, 0)["state"]; state != operation.StateCancelling {
			t.Fatalf("intent state = %v, want cancelling after the cancel request", state)
		}
		if stored, _ := intentRecord(t, db, intentID); stored != operation.StateCancelling {
			t.Fatalf("stored intent state = %s, want cancelling", stored)
		}
		if n := count(t, db, "SELECT count(*) FROM target_intent WHERE intent_id = ? AND cancel_requested_at IS NOT NULL", intentID); n != 1 {
			t.Fatalf("cancel_requested_at rows = %d, want 1", n)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'operation_cancel' AND object_id = ? AND controller_epoch = 1", operationID); n != 1 {
			t.Fatalf("operation_cancel rows = %d, want one with the controller epoch", n)
		}

		state := viewIntent(t, cancelled, 0, 0)["state"]
		if state != operation.StateCancelling {
			t.Fatalf("intent state after the cancel = %v, want cancelling", state)
		}

		stopped := report(t, f, claimed, observed(operation.ProbeUnitActive, effect.StateInactive))
		if !stopped.Accepted || stopped.Reason != attempt.IntentCancelled {
			t.Fatalf("stop observation = %+v, want cancelled", stopped)
		}

		detail := read(t, f, token, clusterOperationPath(clusterA, operationID))
		if detail.Status != http.StatusOK {
			t.Fatalf("read status = %d (%s)", detail.Status, detail.Raw)
		}
		if field(t, detail, "state") != operation.StateCancelled {
			t.Fatalf("operation state = %v, want cancelled", detail.Body["state"])
		}
		intent := viewIntent(t, detail, 0, 0)
		if intent["state"] != operation.StateCancelled {
			t.Fatalf("intent state = %v, want cancelled", intent["state"])
		}
		if intent["deciding_observation_id"] == "" {
			t.Fatalf("intent = %v, want the deciding observation", intent)
		}
		observations := items(t, intent["observations"])
		if len(observations) != 1 {
			t.Fatalf("observations = %v, want the stop observation", observations)
		}
		if object(t, observations[0])["terminal"] != true {
			t.Fatalf("observation = %v, want the deciding observation marked terminal", observations[0])
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'intent_cancelled' AND object_id = ?", intentID); n != 1 {
			t.Fatalf("intent_cancelled rows = %d, want 1", n)
		}
	})
}

func TestACancelWithoutAnObservedStopStaysOpenAndSaysSo(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-cancel-unconfirmed", outcomePlan(operation.EffectSafelyRetransmittable)))
		operationID := field(t, submitted, "operation_id")
		claimed := claimFor(t, f, operationHostA)
		acknowledge(t, f, claimed)

		f.do(t, newClient(t), http.MethodPost, clusterCancelPath(clusterA, operationID), nil, bearer(token))

		stillRunning := report(t, f, claimed, observed(operation.ProbeUnitActive, effect.StateActive))
		if !stillRunning.Accepted || stillRunning.Reason != attempt.IntentCancelling {
			t.Fatalf("observation of work still in place = %+v, want cancelling", stillRunning)
		}

		detail := read(t, f, token, clusterOperationPath(clusterA, operationID))
		if field(t, detail, "state") != operation.StateUnresolved {
			t.Fatalf("operation state = %v, want unresolved while the stop is unconfirmed", detail.Body["state"])
		}
		intent := viewIntent(t, detail, 0, 0)
		if intent["state"] != operation.StateCancelling {
			t.Fatalf("intent state = %v, want cancelling", intent["state"])
		}
		if intent["cancel_requested_at"] == nil {
			t.Fatalf("intent = %v, want the recorded cancel request", intent)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'cancel_unconfirmed'"); n != 1 {
			t.Fatalf("cancel_unconfirmed rows = %d, want 1", n)
		}
		if n := count(t, db, "SELECT count(*) FROM observation WHERE terminal = TRUE"); n != 0 {
			t.Fatalf("terminal observations = %d, want none without a stop", n)
		}

		intentID := field(t, apiResponse{Body: intent, Raw: detail.Raw}, "intent_id")
		decided := f.do(t, newClient(t), http.MethodPost, clusterDecisionPath(clusterA, operationID, intentID), map[string]string{"decision": attempt.DecisionAcceptCancelled}, bearer(token))
		if decided.Status != http.StatusOK {
			t.Fatalf("decision status = %d (%s)", decided.Status, decided.Raw)
		}
		if field(t, decided, "state") != operation.StateCancelled {
			t.Fatalf("operation state = %v, want cancelled after the operator decision", decided.Body["state"])
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'operator_decision' AND object_id = ? AND controller_epoch = 1", intentID); n != 1 {
			t.Fatalf("operator_decision rows = %d, want one with the controller epoch", n)
		}
	})
}

func TestCancellingBeforeAnyWorkStartsIsProofTheIntentNeverRan(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-cancel-never-ran", restartPlan()))
		operationID := field(t, submitted, "operation_id")

		cancelled := f.do(t, newClient(t), http.MethodPost, clusterCancelPath(clusterA, operationID), nil, bearer(token))
		if cancelled.Status != http.StatusOK {
			t.Fatalf("cancel status = %d (%s)", cancelled.Status, cancelled.Raw)
		}
		if field(t, cancelled, "state") != operation.StateCancelled {
			t.Fatalf("operation state = %v, want cancelled when nothing ran", cancelled.Body["state"])
		}
		if n := count(t, db, "SELECT count(*) FROM target_intent t JOIN operation_step s ON s.step_id = t.step_id WHERE s.operation_id = ? AND t.state = 'cancelled'", operationID); n != 3 {
			t.Fatalf("cancelled intents = %d, want all three", n)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none: a cancellation never creates an attempt", n)
		}
		if claimed := claimFor(t, f, operationHostA); claimed.HasWork {
			t.Fatalf("a cancelled operation produced work: %+v", claimed)
		}

		again := f.do(t, newClient(t), http.MethodPost, clusterCancelPath(clusterA, operationID), nil, bearer(token))
		requireRefusal(t, again, http.StatusConflict, "conflict")
		if _, params := refusal(t, again); params["reason"] != "terminal" {
			t.Fatalf("second cancel params = %v, want terminal", params)
		}
	})
}

func TestSafelyRetransmittableReclaimsUnderANewFenceWithinTheBudget(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-retry-retransmittable", outcomePlan(operation.EffectSafelyRetransmittable)))
		operationID := field(t, submitted, "operation_id")
		first := claimFor(t, f, operationHostA)
		acknowledge(t, f, first)
		if decision := report(t, f, first, observed(operation.ProbeUnitActive, effect.StateInactive)); decision.Reason != attempt.IntentUnresolved {
			t.Fatalf("first result = %+v, want unresolved", decision)
		}
		intentID := first.IntentID
		releaseLease(t, db, intentID)

		second := claimFor(t, f, operationHostA)
		if !second.HasWork || second.Fence != first.Fence+1 {
			t.Fatalf("second claim = %+v, want a new attempt at fence %d", second, first.Fence+1)
		}
		if second.Effect.Kind != effect.KindUnitStart {
			t.Fatalf("second effect = %s, want the declared native effect again", effect.KindName(second.Effect.Kind))
		}
		acknowledge(t, f, second)
		report(t, f, second, observed(operation.ProbeUnitActive, effect.StateInactive))
		releaseLease(t, db, intentID)

		third := claimFor(t, f, operationHostA)
		if !third.HasWork || third.Fence != second.Fence+1 {
			t.Fatalf("third claim = %+v, want a new attempt at fence %d", third, second.Fence+1)
		}
		acknowledge(t, f, third)
		report(t, f, third, observed(operation.ProbeUnitActive, effect.StateInactive))
		releaseLease(t, db, intentID)

		if fourth := claimFor(t, f, operationHostA); fourth.HasWork {
			t.Fatalf("fourth claim = %+v, want the automatic budget honoured", fourth)
		}
		state, fence := intentRecord(t, db, intentID)
		if state != attempt.IntentUnresolved || fence != third.Fence {
			t.Fatalf("intent = %s at fence %d, want unresolved at fence %d", state, fence, third.Fence)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt WHERE intent_id = ?", intentID); n != 3 {
			t.Fatalf("attempts = %d, want the first and the two automatic retries", n)
		}
		retries := auditsWithAction(auditChain(t, db), "retry_scheduled")
		if len(retries) != 2 {
			t.Fatalf("retry_scheduled rows = %d, want 2", len(retries))
		}
		for index, row := range retries {
			expectedFence := first.Fence + int64(index) + 1
			if row.Detail["fence"] != float64(expectedFence) {
				t.Fatalf("retry_scheduled detail = %v, want fence %d", row.Detail, expectedFence)
			}
			if row.Detail["attempt_id"] == "" || row.Detail["attempt_id"] == nil {
				t.Fatalf("retry_scheduled detail = %v, want the scheduled attempt", row.Detail)
			}
			if n := count(t, db, "SELECT count(*) FROM attempt WHERE attempt_id = ? AND fence = ?", row.Detail["attempt_id"], expectedFence); n != 1 {
				t.Fatalf("retry_scheduled names an attempt that is not recorded at fence %d", expectedFence)
			}
			if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'retry_scheduled' AND controller_epoch = 1"); n != 2 {
				t.Fatalf("retry_scheduled rows with the epoch = %d, want 2", n)
			}
		}

		detail := read(t, f, token, clusterOperationPath(clusterA, operationID))
		if intent := viewIntent(t, detail, 0, 0); intent["retry_count"] != float64(2) {
			t.Fatalf("intent retry_count = %v, want 2", intent["retry_count"])
		}
	})
}

func TestObserveFirstProbesBeforeItReeffects(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-retry-observe-first", outcomePlan(operation.EffectObserveFirst)))
		operationID := field(t, submitted, "operation_id")
		first := claimFor(t, f, operationHostA)
		acknowledge(t, f, first)
		report(t, f, first, observed(operation.ProbeUnitActive, effect.StateInactive))
		releaseLease(t, db, first.IntentID)

		probe := claimFor(t, f, operationHostA)
		if !probe.HasWork {
			t.Fatal("the observe-first retry was not claimable")
		}
		if probe.Effect.Kind != effect.KindProbe {
			t.Fatalf("retry effect = %s, want a probe-only attempt", effect.KindName(probe.Effect.Kind))
		}
		if probe.Effect.Unit != "odh-datanode-dn7.service" {
			t.Fatalf("probe unit = %q, want the literal unit", probe.Effect.Unit)
		}
		if probe.Fence != first.Fence+1 {
			t.Fatalf("probe fence = %d, want %d", probe.Fence, first.Fence+1)
		}
		acknowledge(t, f, probe)
		if decision := report(t, f, probe, observed(operation.ProbeUnitActive, effect.StateActive)); decision.Reason != attempt.IntentCompleted {
			t.Fatalf("satisfying probe = %+v, want completed without re-effecting", decision)
		}

		detail := read(t, f, token, clusterOperationPath(clusterA, operationID))
		if field(t, detail, "state") != operation.StateCompleted {
			t.Fatalf("operation state = %v, want completed", detail.Body["state"])
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'attempt_issue' AND detail LIKE '%\"effect\":\"probe\"%'"); n != 1 {
			t.Fatalf("probe attempt_issue rows = %d, want 1", n)
		}
	})
}

func TestObserveFirstAllowsOneRetryWhenTheProbeDoesNotSatisfy(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-retry-observe-first-once", outcomePlan(operation.EffectObserveFirst)))
		operationID := field(t, submitted, "operation_id")
		first := claimFor(t, f, operationHostA)
		acknowledge(t, f, first)
		report(t, f, first, observed(operation.ProbeUnitActive, effect.StateInactive))
		releaseLease(t, db, first.IntentID)

		probe := claimFor(t, f, operationHostA)
		if probe.Effect.Kind != effect.KindProbe {
			t.Fatalf("retry effect = %s, want a probe", effect.KindName(probe.Effect.Kind))
		}
		acknowledge(t, f, probe)
		report(t, f, probe, observed(operation.ProbeUnitActive, effect.StateInactive))
		releaseLease(t, db, probe.IntentID)

		retry := claimFor(t, f, operationHostA)
		if !retry.HasWork || retry.Effect.Kind != effect.KindUnitStart {
			t.Fatalf("second retry = %+v, want one effect attempt", retry)
		}
		acknowledge(t, f, retry)
		report(t, f, retry, observed(operation.ProbeUnitActive, effect.StateInactive))
		releaseLease(t, db, retry.IntentID)

		if further := claimFor(t, f, operationHostA); further.HasWork {
			t.Fatalf("further claim = %+v, want no more automatic retries for observe_first", further)
		}

		detail := read(t, f, token, clusterOperationPath(clusterA, operationID))
		if field(t, detail, "state") != operation.StateUnresolved {
			t.Fatalf("operation state = %v, want unresolved", detail.Body["state"])
		}
	})
}

func TestNonRetryableRefusesAutomaticRetryUntilAnOperatorDecides(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-retry-non-retryable", outcomePlan(operation.EffectNonRetryable)))
		operationID := field(t, submitted, "operation_id")
		first := claimFor(t, f, operationHostA)
		acknowledge(t, f, first)
		report(t, f, first, observed(operation.ProbeUnitActive, effect.StateInactive))
		releaseLease(t, db, first.IntentID)

		if retry := claimFor(t, f, operationHostA); retry.HasWork {
			t.Fatalf("automatic claim = %+v, want none for a non_retryable intent", retry)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'retry_scheduled'"); n != 0 {
			t.Fatalf("retry_scheduled rows = %d, want none", n)
		}

		decided := f.do(t, newClient(t), http.MethodPost, clusterDecisionPath(clusterA, operationID, first.IntentID), map[string]string{"decision": attempt.DecisionRetry}, bearer(token))
		if decided.Status != http.StatusOK {
			t.Fatalf("decision status = %d (%s)", decided.Status, decided.Raw)
		}
		if intent := viewIntent(t, decided, 0, 0); intent["state"] != operation.StateNotRun {
			t.Fatalf("intent state = %v, want not_run after the retry decision", intent["state"])
		}

		second := claimFor(t, f, operationHostA)
		if !second.HasWork || second.Fence != first.Fence+1 {
			t.Fatalf("claim after the decision = %+v, want a new attempt at fence %d", second, first.Fence+1)
		}
		if second.Effect.Kind != effect.KindUnitStart {
			t.Fatalf("claim after the decision = %s, want the declared effect", effect.KindName(second.Effect.Kind))
		}
	})
}

func TestOperatorDecisionsOnlyMoveAnOpenIntent(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-decision-open", outcomePlan(operation.EffectObserveFirst)))
		operationID := field(t, submitted, "operation_id")
		claimed := claimFor(t, f, operationHostA)
		acknowledge(t, f, claimed)
		report(t, f, claimed, observed(operation.ProbeUnitActive, effect.StateInactive))

		unknown := f.do(t, newClient(t), http.MethodPost, clusterDecisionPath(clusterA, operationID, claimed.IntentID), map[string]string{"decision": "resend"}, bearer(token))
		requireRefusal(t, unknown, http.StatusBadRequest, "invalid_request")
		if _, params := refusal(t, unknown); params["field"] != "decision" {
			t.Fatalf("unknown decision params = %v", params)
		}

		missing := f.do(t, newClient(t), http.MethodPost, clusterDecisionPath(clusterA, operationID, "intent_missing"), map[string]string{"decision": attempt.DecisionRetry}, bearer(token))
		requireRefusal(t, missing, http.StatusNotFound, "not_found")

		failed := f.do(t, newClient(t), http.MethodPost, clusterDecisionPath(clusterA, operationID, claimed.IntentID), map[string]string{"decision": attempt.DecisionAcceptFailed}, bearer(token))
		if failed.Status != http.StatusOK {
			t.Fatalf("decision status = %d (%s)", failed.Status, failed.Raw)
		}
		if field(t, failed, "state") != operation.StateFailed {
			t.Fatalf("operation state = %v, want failed", failed.Body["state"])
		}
		if intent := viewIntent(t, failed, 0, 0); intent["state"] != operation.StateFailed {
			t.Fatalf("intent state = %v, want failed", intent["state"])
		}

		again := f.do(t, newClient(t), http.MethodPost, clusterDecisionPath(clusterA, operationID, claimed.IntentID), map[string]string{"decision": attempt.DecisionAcceptCancelled}, bearer(token))
		requireRefusal(t, again, http.StatusConflict, "conflict")
		if _, params := refusal(t, again); params["reason"] != "not_open" {
			t.Fatalf("terminal decision params = %v, want not_open", params)
		}

		chain := auditChain(t, db)
		row := requireLastAudit(t, chain, "operator_decision")
		if row.ObjectID != claimed.IntentID || row.Actor != managerUsername {
			t.Fatalf("operator_decision row = %+v", row)
		}
		if row.Detail["decision"] != attempt.DecisionAcceptFailed {
			t.Fatalf("operator_decision detail = %v", row.Detail)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'operator_decision' AND controller_epoch = 1"); n != 1 {
			t.Fatalf("operator_decision rows with the epoch = %d, want 1", n)
		}
	})
}

func TestDependentStepsStopAndTheirIntentsNeverRun(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-dependency", dependentPlan()))
		operationID := field(t, submitted, "operation_id")
		first := claimFor(t, f, operationHostA)
		if !first.HasWork {
			t.Fatal("the first step received no work")
		}
		acknowledge(t, f, first)
		if decision := report(t, f, first, observed("", "")); decision.Reason != attempt.IntentUnresolved {
			t.Fatalf("result without evidence = %+v, want unresolved", decision)
		}

		if next := claimFor(t, f, operationHostB); next.HasWork {
			t.Fatalf("a dependent step was claimed while its upstream was unresolved: %+v", next)
		}

		detail := read(t, f, token, clusterOperationPath(clusterA, operationID))
		if field(t, detail, "state") != operation.StateUnresolved {
			t.Fatalf("operation state = %v, want unresolved", detail.Body["state"])
		}
		steps := items(t, detail.Body["steps"])
		for _, index := range []int{1, 2} {
			step := object(t, steps[index])
			if step["state"] != "blocked" {
				t.Fatalf("dependent step %d state = %v, want blocked", index, step["state"])
			}
			for _, value := range items(t, step["intents"]) {
				intent := object(t, value)
				if intent["state"] != operation.StateCancelled {
					t.Fatalf("dependent intent = %v, want cancelled", intent["state"])
				}
				if attempts := items(t, intent["attempts"]); len(attempts) != 0 {
					t.Fatalf("dependent intent attempts = %v, want none", attempts)
				}
			}
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 1 {
			t.Fatalf("attempts = %d, want only the upstream attempt", n)
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'intent_cancelled' AND detail LIKE '%step_blocked%'"); n != 2 {
			t.Fatalf("blocked intent_cancelled rows = %d, want 2", n)
		}

		independent := claimFor(t, f, operationHostC)
		if !independent.HasWork {
			t.Fatal("the independent step received no work")
		}
		acknowledge(t, f, independent)
		if decision := report(t, f, independent, observed(operation.ProbeUnitActive, effect.StateActive)); decision.Reason != attempt.IntentCompleted {
			t.Fatalf("independent result = %+v, want completed", decision)
		}

		after := read(t, f, token, clusterOperationPath(clusterA, operationID))
		steps = items(t, after.Body["steps"])
		if object(t, steps[1])["state"] != "blocked" || object(t, steps[2])["state"] != "blocked" {
			t.Fatalf("dependent steps = %v/%v, want them to stay blocked",
				object(t, steps[1])["state"], object(t, steps[2])["state"])
		}

		decided := f.do(t, newClient(t), http.MethodPost, clusterDecisionPath(clusterA, operationID, first.IntentID), map[string]string{"decision": attempt.DecisionAcceptFailed}, bearer(token))
		if decided.Status != http.StatusOK {
			t.Fatalf("decision status = %d (%s)", decided.Status, decided.Raw)
		}
		if field(t, decided, "state") != operation.StateFailed {
			t.Fatalf("operation state = %v, want failed", decided.Body["state"])
		}
		steps = items(t, decided.Body["steps"])
		if object(t, steps[1])["state"] != "blocked" || object(t, steps[2])["state"] != "blocked" {
			t.Fatalf("dependent steps = %v/%v, want them to stay blocked",
				object(t, steps[1])["state"], object(t, steps[2])["state"])
		}
		if n := count(t, db, "SELECT count(*) FROM attempt"); n != 2 {
			t.Fatalf("attempts = %d, want the upstream and the independent attempt", n)
		}
	})
}

func TestTheOperationDetailListsEveryObservation(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-observation-history", outcomePlan(operation.EffectObserveFirst)))
		operationID := field(t, submitted, "operation_id")
		claimed := claimFor(t, f, operationHostA)
		acknowledge(t, f, claimed)
		report(t, f, claimed, observed(operation.ProbeUnitActive, effect.StateInactive))

		detail := read(t, f, token, clusterOperationPath(clusterA, operationID))
		intent := viewIntent(t, detail, 0, 0)
		observations := items(t, intent["observations"])
		if len(observations) != 1 {
			t.Fatalf("observations = %v, want one", observations)
		}
		observation := object(t, observations[0])
		if observation["probe"] != operation.ProbeUnitActive || observation["observed_state"] != effect.StateInactive {
			t.Fatalf("observation = %v, want the measured probe and state", observation)
		}
		if observation["satisfies_success"] != false || observation["terminal"] != false {
			t.Fatalf("observation = %v, want a non-satisfying non-terminal observation", observation)
		}
		if observation["observed_at"] == nil || observation["attempt_id"] != claimed.AttemptID {
			t.Fatalf("observation = %v, want the attempt and the database time", observation)
		}
		if intent["deciding_observation_id"] != "" {
			t.Fatalf("intent = %v, want no deciding observation for an unresolved intent", intent)
		}
	})
}

func TestTheManagerWideCancelCoversWildcardOperationsOnly(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, managerOperationsPath, submitBody("key-wide-cancel", outcomePlan(operation.EffectObserveFirst)))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := field(t, submitted, "operation_id")

		cancelled := f.do(t, newClient(t), http.MethodPost, managerOperationPath(operationID)+"/cancel", nil, bearer(token))
		if cancelled.Status != http.StatusOK {
			t.Fatalf("cancel status = %d (%s)", cancelled.Status, cancelled.Raw)
		}
		if field(t, cancelled, "state") != operation.StateCancelled {
			t.Fatalf("operation state = %v, want cancelled", cancelled.Body["state"])
		}
		if field(t, cancelled, "scope") != "*" {
			t.Fatalf("scope = %v, want *", cancelled.Body["scope"])
		}
		row := requireLastAudit(t, auditChain(t, db), "operation_cancel")
		if row.Scope != "*" || row.ObjectID != operationID {
			t.Fatalf("operation_cancel row = %+v, want the wildcard scope", row)
		}

		scoped := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-scoped-cancel", outcomePlan(operation.EffectObserveFirst)))
		scopedID := field(t, scoped, "operation_id")
		foreign := f.do(t, newClient(t), http.MethodPost, managerOperationPath(scopedID)+"/cancel", nil, bearer(token))
		requireRefusal(t, foreign, http.StatusNotFound, "not_found")
		if n := count(t, db, "SELECT count(*) FROM operation WHERE operation_id = ? AND state = 'approved'", scopedID); n != 1 {
			t.Fatalf("the cluster operation was touched by the Manager-wide cancel")
		}
	})
}

func TestCancelAndDecisionRequireTheControllerEpoch(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		writer := newAuthority(t, db, 30*time.Second, 10*time.Second)
		takeEpoch(t, writer)
		standby := newAuthority(t, db, 30*time.Second, 10*time.Second)
		takeEpoch(t, standby)

		active := newOperationFixtureWith(t, db, writer)
		reader := newOperationFixtureWith(t, db, standby)
		token := operatorToken(t, active)

		submitted := submit(t, active, token, clusterOperationsPath(clusterA), submitBody("key-epoch-cancel", outcomePlan(operation.EffectObserveFirst)))
		operationID := field(t, submitted, "operation_id")
		detail := read(t, active, token, clusterOperationPath(clusterA, operationID))
		intentID := field(t, apiResponse{Body: viewIntent(t, detail, 0, 0), Raw: detail.Raw}, "intent_id")

		refused := reader.do(t, newClient(t), http.MethodPost, clusterCancelPath(clusterA, operationID), nil, bearer(token))
		requireRefusal(t, refused, http.StatusForbidden, api.CodeForbidden)
		if _, params := refusal(t, refused); params["reason"] != "epoch_not_held" {
			t.Fatalf("cancel refusal params = %v, want the epoch reason", params)
		}
		if denial := requireLastAudit(t, auditChain(t, db), "deny"); denial.ObjectID != "cancelClusterOperation" {
			t.Fatalf("denial = %+v, want the audited epoch refusal", denial)
		}

		refusedDecision := reader.do(t, newClient(t), http.MethodPost, clusterDecisionPath(clusterA, operationID, intentID), map[string]string{"decision": attempt.DecisionRetry}, bearer(token))
		requireRefusal(t, refusedDecision, http.StatusForbidden, api.CodeForbidden)
		if denial := requireLastAudit(t, auditChain(t, db), "deny"); denial.ObjectID != "decideClusterOperationIntent" {
			t.Fatalf("denial = %+v, want the audited epoch refusal", denial)
		}

		if n := count(t, db, "SELECT count(*) FROM operation WHERE operation_id = ? AND state = 'approved'", operationID); n != 1 {
			t.Fatal("a standby changed the operation")
		}
		if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'operation_cancel'"); n != 0 {
			t.Fatalf("operation_cancel rows = %d, want none", n)
		}
	})
}
