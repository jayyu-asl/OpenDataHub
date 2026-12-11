package seama_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const attemptAgentID = "agent-seam-a"

func singleOperationPlan() map[string]any {
	return map[string]any{
		"steps": []any{
			map[string]any{
				"name": "start-datanode",
				"targets": []any{
					operationTarget("datanode/"+operationHostA+"/dn7", "running", operation.ProbeUnitActive, operation.EffectObserveFirst),
				},
			},
		},
	}
}

func TestTheOperationReportsItsAttemptsAndTheRefusalKind(t *testing.T) {
	t.Parallel()

	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newOperationFixture(t, db)
		token := operatorToken(t, f)

		submitted := submit(t, f, token, clusterOperationsPath(clusterA), submitBody("key-attempts", singleOperationPlan()))
		if submitted.Status != http.StatusCreated {
			t.Fatalf("submit status = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := field(t, submitted, "operation_id")

		manager, err := attempt.New(attempt.Options{DB: db, Epoch: holdingEpoch{}, Derivation: declaredDerivation(t)})
		if err != nil {
			t.Fatalf("build the attempt manager: %v", err)
		}
		ctx := context.Background()
		claimed, err := manager.Claim(ctx, attempt.ClaimInput{AgentID: attemptAgentID, Host: operationHostA})
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		if !claimed.HasWork {
			t.Fatal("the claim received no work")
		}
		if decision, err := manager.Ack(ctx, attemptAgentID, claimed.AttemptID, claimed.Fence); err != nil || !decision.Accepted {
			t.Fatalf("ack = %+v (%v), want accepted", decision, err)
		}
		decision, err := manager.Result(ctx, attempt.ResultInput{
			AgentID:       attemptAgentID,
			AttemptID:     claimed.AttemptID,
			Fence:         claimed.Fence,
			Outcome:       effect.OutcomeFailed,
			RefusalKind:   effect.RefusalWrongTargetState,
			Probe:         operation.ProbeUnitActive,
			ObservedState: effect.StateInactive,
		})
		if err != nil {
			t.Fatalf("result: %v", err)
		}
		if !decision.Accepted || decision.Reason != operation.StateFailed {
			t.Fatalf("result = %+v, want failed", decision)
		}

		detail := read(t, f, token, clusterOperationPath(clusterA, operationID))
		if detail.Status != http.StatusOK {
			t.Fatalf("read status = %d (%s)", detail.Status, detail.Raw)
		}
		if field(t, detail, "state") != operation.StateFailed {
			t.Fatalf("state = %v, want failed", detail.Body["state"])
		}

		steps := items(t, detail.Body["steps"])
		intents := items(t, object(t, steps[0])["intents"])
		intent := object(t, intents[0])
		if intent["state"] != operation.StateFailed {
			t.Fatalf("intent state = %v, want failed", intent["state"])
		}
		if intent["refusal_kind"] != effect.RefusalWrongTargetState {
			t.Fatalf("intent refusal kind = %v, want %s", intent["refusal_kind"], effect.RefusalWrongTargetState)
		}
		attempts := items(t, intent["attempts"])
		if len(attempts) != 1 {
			t.Fatalf("attempts = %v, want one", attempts)
		}
		exposed := object(t, attempts[0])
		if exposed["state"] != attempt.AttemptResultReceived {
			t.Fatalf("attempt state = %v, want %s", exposed["state"], attempt.AttemptResultReceived)
		}
		if exposed["refusal_kind"] != effect.RefusalWrongTargetState {
			t.Fatalf("attempt refusal kind = %v, want %s", exposed["refusal_kind"], effect.RefusalWrongTargetState)
		}
		if exposed["fence"] != float64(claimed.Fence) {
			t.Fatalf("attempt fence = %v, want %d", exposed["fence"], claimed.Fence)
		}

		counts := counts(t, object(t, detail.Body["progress"])["counts"])
		if counts[operation.StateFailed] != 1 || counts[operation.StateCompleted] != 0 {
			t.Fatalf("progress counts = %+v, want one failed intent", counts)
		}

		var stored int
		if err := db.SQL().QueryRowContext(ctx, db.Rebind("SELECT count(*) FROM observation WHERE intent_id = ? AND terminal = TRUE"), claimed.IntentID).Scan(&stored); err != nil {
			t.Fatalf("read the observations: %v", err)
		}
		if stored != 0 {
			t.Fatalf("terminal observations = %d, want none without a satisfying observation", stored)
		}
	})
}
