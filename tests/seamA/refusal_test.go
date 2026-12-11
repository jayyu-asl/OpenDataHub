package seama_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/cli"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const refusalAgentID = "agent-refusal"

func refusalPlan(effectClass string) map[string]any {
	return map[string]any{
		"steps": []any{
			map[string]any{
				"name": "start-namenode",
				"targets": []any{
					operationTarget("namenode/"+operationHostA+"/nn1", "running", operation.ProbeUnitActive, effectClass),
				},
			},
		},
	}
}

func reviewedEntry(t *testing.T, verb string, unit string) privilege.Control {
	t.Helper()

	control, admitted := privilege.Admit(deploymentManifest(t)).UnitControl(verb, unit)
	if !admitted {
		t.Fatalf("the manifest admits no %s of %s", verb, unit)
	}
	return control
}

func claimRefusal(t *testing.T, f *fixture) attempt.Claimed {
	t.Helper()

	claimed, err := f.attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: refusalAgentID, Host: operationHostA})
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if !claimed.HasWork {
		t.Fatal("the approved operation carries work that no claim received")
	}
	return claimed
}

func acknowledgeRefusal(t *testing.T, f *fixture, claimed attempt.Claimed) {
	t.Helper()

	decision, err := f.attempts.Ack(context.Background(), refusalAgentID, claimed.AttemptID, claimed.Fence)
	if err != nil {
		t.Fatalf("ack: %v", err)
	}
	if !decision.Accepted {
		t.Fatalf("ack = %+v, want accepted", decision)
	}
}

func reportRefusal(t *testing.T, f *fixture, claimed attempt.Claimed, input attempt.ResultInput) attempt.Decision {
	t.Helper()

	input.AgentID = refusalAgentID
	input.AttemptID = claimed.AttemptID
	input.Fence = claimed.Fence
	decision, err := f.attempts.Result(context.Background(), input)
	if err != nil {
		t.Fatalf("result: %v", err)
	}
	return decision
}

func cliOperation(t *testing.T, f *fixture, token string, operationID string) map[string]any {
	t.Helper()

	out := &bytes.Buffer{}
	errOut := &bytes.Buffer{}
	if err := cli.Execute([]string{
		"getClusterOperation",
		"--cluster", clusterA,
		"--operation_id", operationID,
		"--server", f.server.URL,
		"--token", token,
		"--json",
	}, out, errOut); err != nil {
		t.Fatalf("getClusterOperation: %v (%s)", err, errOut.String())
	}

	var document map[string]any
	if err := json.Unmarshal(out.Bytes(), &document); err != nil {
		t.Fatalf("decode the command line output %q: %v", out.String(), err)
	}
	return document
}

func refusalOfIntent(t *testing.T, document map[string]any) (map[string]any, map[string]any) {
	t.Helper()

	steps := items(t, document["steps"])
	intents := items(t, object(t, steps[0])["intents"])
	intent := object(t, intents[0])
	attempts := items(t, intent["attempts"])
	return intent, object(t, attempts[0])
}

func TestTheThreeRefusalKindsStayDistinctInTheRecordAndThroughTheApiAndTheCli(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)
		control := reviewedEntry(t, "start", "odh-namenode-nn1.service")

		kinds := []struct {
			kind        string
			missingList string
			privileges  []string
		}{
			{kind: effect.RefusalPolicyRefused, missingList: control.Account, privileges: []string{control.Text()}},
			{kind: effect.RefusalCommandFailed},
			{kind: effect.RefusalWrongTargetState},
		}

		for _, tc := range kinds {
			t.Run(tc.kind, func(t *testing.T) {
				submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-kind-"+tc.kind, refusalPlan(operation.EffectSafelyRetransmittable)))
				if submitted.Status != http.StatusCreated {
					t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
				}
				operationID := field(t, submitted, "operation_id")

				claimed := claimRefusal(t, f)
				acknowledgeRefusal(t, f, claimed)
				decision := reportRefusal(t, f, claimed, attempt.ResultInput{
					Outcome:           effect.OutcomeFailed,
					RefusalKind:       tc.kind,
					Probe:             operation.ProbeUnitActive,
					ObservedState:     "native_error=" + sha256Of("the host answered"),
					MissingPrivileges: tc.privileges,
					Operation:         "unit_start",
					Command:           control.Text(),
					MissingList:       tc.missingList,
				})
				if !decision.Accepted || decision.Reason != attempt.IntentFailed {
					t.Fatalf("result = %+v, want a failed intent", decision)
				}

				for name, document := range map[string]map[string]any{"the API": read(t, f, token, clusterOperationPath(clusterA, operationID)).Body, "the command line": cliOperation(t, f, token, operationID)} {
					intent, exposed := refusalOfIntent(t, document)
					if intent["refusal_kind"] != tc.kind || exposed["refusal_kind"] != tc.kind {
						t.Fatalf("%s refusal kind = %v / %v, want %s", name, intent["refusal_kind"], exposed["refusal_kind"], tc.kind)
					}
					if intent["refusal_operation"] != "unit_start" || exposed["refusal_operation"] != "unit_start" {
						t.Fatalf("%s refusal operation = %v / %v, want unit_start", name, intent["refusal_operation"], exposed["refusal_operation"])
					}
					if intent["refusal_command"] != control.Text() || exposed["refusal_command"] != control.Text() {
						t.Fatalf("%s refusal command = %v / %v, want the literal command", name, intent["refusal_command"], exposed["refusal_command"])
					}
					if intent["refusal_missing_list"] != tc.missingList || exposed["refusal_missing_list"] != tc.missingList {
						t.Fatalf("%s refusal missing list = %v / %v, want %q", name, intent["refusal_missing_list"], exposed["refusal_missing_list"], tc.missingList)
					}
					observations := items(t, intent["observations"])
					if len(observations) != 1 {
						t.Fatalf("%s observations = %v, want the recorded evidence", name, observations)
					}
					observed, _ := object(t, observations[0])["observed_state"].(string)
					if len(observed) != len("native_error=")+64 || observed[:len("native_error=")] != "native_error=" {
						t.Fatalf("%s observed state = %q, want a digest and never the host's prose", name, observed)
					}
				}

				failed := requireLastAudit(t, auditChain(t, db), "intent_failed")
				recordedList, _ := failed.Detail["missing_list"].(string)
				if failed.Detail["refusal_kind"] != tc.kind || recordedList != tc.missingList {
					t.Fatalf("intent_failed detail = %v, want the refusal kind %s", failed.Detail, tc.kind)
				}
			})
		}

		if n := count(t, db, "SELECT count(DISTINCT refusal_kind) FROM attempt"); n != 3 {
			t.Fatalf("distinct recorded refusal kinds = %d, want three", n)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt WHERE refusal_missing_list <> ''"); n != 1 {
			t.Fatalf("attempts naming a missing list = %d, want only the policy refusal", n)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt WHERE refusal_kind <> ? AND refusal_missing_list <> ''", effect.RefusalPolicyRefused); n != 0 {
			t.Fatalf("a refusal that is not a policy refusal named a missing list %d times", n)
		}
	})
}

func TestAResultThatContradictsItsRefusalKindChangesNoOutcome(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)
		control := reviewedEntry(t, "start", "odh-namenode-nn1.service")

		contradictions := []struct {
			name  string
			input attempt.ResultInput
		}{
			{
				name: "a command failure naming a missing list",
				input: attempt.ResultInput{
					Outcome:     effect.OutcomeFailed,
					RefusalKind: effect.RefusalCommandFailed,
					Probe:       operation.ProbeUnitActive,
					Operation:   "unit_start",
					Command:     control.Text(),
					MissingList: control.Account,
				},
			},
			{
				name: "a policy refusal naming a command without its list",
				input: attempt.ResultInput{
					Outcome:     effect.OutcomeFailed,
					RefusalKind: effect.RefusalPolicyRefused,
					Probe:       operation.ProbeUnitActive,
					Operation:   "unit_start",
					Command:     control.Text(),
				},
			},
			{
				name: "a policy refusal naming a list without its command",
				input: attempt.ResultInput{
					Outcome:     effect.OutcomeFailed,
					RefusalKind: effect.RefusalPolicyRefused,
					Probe:       operation.ProbeUnitActive,
					Operation:   "unit_start",
					MissingList: control.Account,
				},
			},
			{
				name: "an observation naming a refusal field",
				input: attempt.ResultInput{
					Outcome:       effect.OutcomeObserved,
					Probe:         operation.ProbeUnitActive,
					ObservedState: effect.StateInactive,
					Operation:     "unit_start",
					Command:       control.Text(),
				},
			},
		}

		for _, tc := range contradictions {
			t.Run(tc.name, func(t *testing.T) {
				submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-contradiction-"+tc.name, refusalPlan(operation.EffectSafelyRetransmittable)))
				operationID := field(t, submitted, "operation_id")
				claimed := claimRefusal(t, f)
				acknowledgeRefusal(t, f, claimed)

				decision := reportRefusal(t, f, claimed, tc.input)
				if decision.Accepted || decision.Reason != attempt.ReasonInvalidResult {
					t.Fatalf("result = %+v, want invalid_result", decision)
				}
				if state, _ := intentRecord(t, db, claimed.IntentID); state != attempt.IntentExecuting {
					t.Fatalf("intent state = %s, want executing: a contradictory result decides nothing", state)
				}
				if n := count(t, db, "SELECT count(*) FROM attempt WHERE attempt_id = ? AND state = ?", claimed.AttemptID, attempt.AttemptResultReceived); n != 0 {
					t.Fatalf("recorded attempts = %d, want none", n)
				}
				if n := count(t, db, "SELECT count(*) FROM management_audit WHERE action = 'intent_failed' AND object_id = ?", claimed.IntentID); n != 0 {
					t.Fatalf("intent_failed rows = %d, want none", n)
				}

				detail := read(t, f, token, clusterOperationPath(clusterA, operationID))
				intent, _ := refusalOfIntent(t, detail.Body)
				if intent["refusal_kind"] != "" || intent["refusal_command"] != "" || intent["refusal_missing_list"] != "" {
					t.Fatalf("intent = %v, want no refusal recorded", intent)
				}
			})
		}
	})
}

func TestAManagerPolicyRefusalMustNameTheOperationTheCommandAndTheMissingList(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)
		control := reviewedEntry(t, "start", "odh-namenode-nn1.service")

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-manager-refusal", refusalPlan(operation.EffectSafelyRetransmittable)))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
		}

		claimed := claimRefusal(t, f)
		acknowledgeRefusal(t, f, claimed)
		decision := reportRefusal(t, f, claimed, attempt.ResultInput{
			Outcome:           effect.OutcomeFailed,
			RefusalKind:       effect.RefusalPolicyRefused,
			Probe:             operation.ProbeUnitActive,
			MissingPrivileges: []string{control.Text()},
			Source:            attempt.SourceManager,
		})
		if decision.Accepted || decision.Reason != attempt.ReasonInvalidResult {
			t.Fatalf("a Manager policy refusal naming no operation, command or list = %+v, want invalid_result", decision)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt WHERE attempt_id = ? AND state = ?", claimed.AttemptID, attempt.AttemptResultReceived); n != 0 {
			t.Fatalf("recorded attempts = %d, want none", n)
		}
	})
}

func TestAPolicyRefusedIntentIsTerminalAndIsNeverReclaimed(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)
		control := reviewedEntry(t, "start", "odh-namenode-nn1.service")

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-terminal-refusal", refusalPlan(operation.EffectSafelyRetransmittable)))
		operationID := field(t, submitted, "operation_id")
		claimed := claimRefusal(t, f)
		acknowledgeRefusal(t, f, claimed)
		reportRefusal(t, f, claimed, attempt.ResultInput{
			Outcome:           effect.OutcomeFailed,
			RefusalKind:       effect.RefusalPolicyRefused,
			Probe:             operation.ProbeUnitActive,
			ObservedState:     "native_error=" + sha256Of("sudo: a password is required"),
			MissingPrivileges: []string{control.Text()},
			Operation:         "unit_start",
			Command:           control.Text(),
			MissingList:       control.Account,
		})

		releaseLease(t, db, claimed.IntentID)
		again, err := f.attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: refusalAgentID, Host: operationHostA})
		if err != nil {
			t.Fatalf("claim after the refusal: %v", err)
		}
		if again.HasWork {
			t.Fatalf("claim = %+v, want no work: a policy refusal is never retried automatically", again)
		}
		if n := count(t, db, "SELECT count(*) FROM attempt WHERE intent_id = ?", claimed.IntentID); n != 1 {
			t.Fatalf("attempts = %d, want the refused attempt and nothing else", n)
		}
		if rows := auditsWithAction(auditChain(t, db), "retry_scheduled"); len(rows) != 0 {
			t.Fatalf("retry_scheduled rows = %+v, want none", rows)
		}

		decided := f.do(t, newClient(t), http.MethodPost, clusterDecisionPath(clusterA, operationID, claimed.IntentID), map[string]string{"decision": attempt.DecisionRetry}, bearer(token))
		requireRefusal(t, decided, http.StatusConflict, "conflict")
		if _, params := refusal(t, decided); params["reason"] != "not_open" {
			t.Fatalf("retry decision params = %v, want not_open", params)
		}
		if state, _ := intentRecord(t, db, claimed.IntentID); state != attempt.IntentFailed {
			t.Fatalf("intent state = %s, want failed", state)
		}

		detail := read(t, f, token, clusterOperationPath(clusterA, operationID))
		if field(t, detail, "state") != operation.StateFailed {
			t.Fatalf("operation state = %v, want failed", detail.Body["state"])
		}
		intent, _ := refusalOfIntent(t, detail.Body)
		if intent["state"] != operation.StateFailed || intent["refusal_kind"] != effect.RefusalPolicyRefused {
			t.Fatalf("intent = %v, want the terminal policy refusal", intent)
		}
	})
}

func sameEffect(left, right effect.TypedEffect) bool {
	return left.Kind == right.Kind && left.Unit == right.Unit && left.Target == right.Target &&
		strings.Join(left.Argv, " ") == strings.Join(right.Argv, " ") && string(left.Stdin) == string(right.Stdin)
}

func TestATimeoutAndItsRetryDispatchTheSameReviewedEntry(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)
		emitted := deploymentEmitted(t)
		carried := emittedEntries(t, emitted)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-timeout-retry", refusalPlan(operation.EffectSafelyRetransmittable)))
		operationID := field(t, submitted, "operation_id")

		first := claimRefusal(t, f)
		releaseLease(t, db, first.IntentID)

		second := claimRefusal(t, f)
		if second.Fence != first.Fence+1 || second.IntentID != first.IntentID {
			t.Fatalf("retry = %+v, want the same intent under a new fence", second)
		}
		if !sameEffect(second.Effect, first.Effect) {
			t.Fatalf("retry effect = %+v, want the first effect %+v", second.Effect, first.Effect)
		}
		control := reviewedEntry(t, "start", second.Effect.Unit)
		if !carried[control.Text()] {
			t.Fatalf("the reviewed entry %q is in no emitted list", control.Text())
		}

		issued := auditsWithAction(auditChain(t, db), "attempt_issue")
		if len(issued) != 2 {
			t.Fatalf("attempt_issue rows = %+v, want the first attempt and its retry", issued)
		}
		for _, row := range issued {
			if row.Detail["unit"] != second.Effect.Unit || row.Detail["effect"] != effect.KindName(second.Effect.Kind) {
				t.Fatalf("attempt_issue detail = %v, want the same dispatched effect", row.Detail)
			}
		}
		if n := count(t, db, "SELECT count(*) FROM target_intent WHERE intent_id = ?", second.IntentID); n != 1 {
			t.Fatalf("intents = %d, want the one approved intent", n)
		}
		after := emittedEntries(t, deploymentEmitted(t))
		if len(after) != len(carried) {
			t.Fatalf("the emitted lists carry %d entries after the retry, want %d", len(after), len(carried))
		}
		for entry := range carried {
			if !after[entry] {
				t.Fatalf("the emitted entry %q disappeared after the retry", entry)
			}
		}
		if state, _ := intentRecord(t, db, second.IntentID); state != attempt.IntentExecuting {
			t.Fatalf("intent state = %s, want executing after the retry", state)
		}
		if field(t, read(t, f, token, clusterOperationPath(clusterA, operationID)), "state") != operation.StateRunning {
			t.Fatal("the operation did not stay open across the retry")
		}
	})
}

func TestAPolicyRefusalNamesTheOperationTheCommandAndTheMissingList(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-policy-refusal", refusalPlan(operation.EffectSafelyRetransmittable)))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := field(t, submitted, "operation_id")

		claimed := claimRefusal(t, f)
		if claimed.Effect.Kind != effect.KindUnitStart || claimed.Effect.Unit != "odh-namenode-nn1.service" {
			t.Fatalf("dispatched effect = %+v, want the declared unit start", claimed.Effect)
		}
		control := reviewedEntry(t, "start", claimed.Effect.Unit)
		acknowledgeRefusal(t, f, claimed)

		decision := reportRefusal(t, f, claimed, attempt.ResultInput{
			Outcome:           effect.OutcomeFailed,
			RefusalKind:       effect.RefusalPolicyRefused,
			Probe:             operation.ProbeUnitActive,
			ObservedState:     "native_error=" + sha256Of("sudo: a password is required"),
			MissingPrivileges: []string{control.Text()},
			Operation:         "unit_start",
			Command:           control.Text(),
			MissingList:       control.Account,
		})
		if !decision.Accepted || decision.Reason != attempt.IntentFailed {
			t.Fatalf("policy refusal = %+v, want a failed intent", decision)
		}

		detail := read(t, f, token, clusterOperationPath(clusterA, operationID))
		if detail.Status != http.StatusOK {
			t.Fatalf("read status = %d (%s)", detail.Status, detail.Raw)
		}
		for name, document := range map[string]map[string]any{"the API": detail.Body, "the command line": cliOperation(t, f, token, operationID)} {
			intent, exposed := refusalOfIntent(t, document)
			if intent["refusal_kind"] != effect.RefusalPolicyRefused {
				t.Fatalf("%s intent refusal kind = %v, want policy_refused", name, intent["refusal_kind"])
			}
			if intent["refusal_operation"] != "unit_start" {
				t.Fatalf("%s intent refusal operation = %v, want unit_start", name, intent["refusal_operation"])
			}
			if intent["refusal_command"] != control.Text() {
				t.Fatalf("%s intent refusal command = %v, want the literal command %q", name, intent["refusal_command"], control.Text())
			}
			if intent["refusal_missing_list"] != control.Account {
				t.Fatalf("%s intent refusal missing list = %v, want %q", name, intent["refusal_missing_list"], control.Account)
			}
			if exposed["refusal_kind"] != effect.RefusalPolicyRefused || exposed["refusal_command"] != control.Text() || exposed["refusal_missing_list"] != control.Account || exposed["refusal_operation"] != "unit_start" {
				t.Fatalf("%s attempt = %v, want the policy refusal it recorded", name, exposed)
			}
		}

		var storedOperation, storedCommand, storedList string
		query := db.Rebind("SELECT refusal_operation, refusal_command, refusal_missing_list FROM attempt WHERE attempt_id = ?")
		if err := db.SQL().QueryRowContext(context.Background(), query, claimed.AttemptID).Scan(&storedOperation, &storedCommand, &storedList); err != nil {
			t.Fatalf("read the recorded refusal: %v", err)
		}
		if storedOperation != "unit_start" || storedCommand != control.Text() || storedList != control.Account {
			t.Fatalf("stored refusal = %q / %q / %q, want the operation, the literal command and the list", storedOperation, storedCommand, storedList)
		}

		failed := requireLastAudit(t, auditChain(t, db), "intent_failed")
		if failed.Detail["refusal_kind"] != effect.RefusalPolicyRefused {
			t.Fatalf("intent_failed detail = %v, want the refusal kind", failed.Detail)
		}
		if failed.Detail["operation"] != "unit_start" || failed.Detail["command"] != control.Text() || failed.Detail["missing_list"] != control.Account {
			t.Fatalf("intent_failed detail = %v, want the operation, the literal command and the list", failed.Detail)
		}
	})
}
