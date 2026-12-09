package attempt_test

import (
	"context"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func componentPlan() operation.Plan {
	return operation.Plan{Steps: []operation.Step{{
		Name: "install",
		Targets: []operation.Target{{
			Ref:          "synthetic/" + testHost + "/syn1",
			DesiredState: effect.StateInstalled,
			Probe:        effect.ProbeComponentInstalled,
			EffectClass:  operation.EffectSafelyRetransmittable,
		}},
	}}}
}

func TestTheManagerHoldsAComponentOperationThatAnAgentIsNeverGiven(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newBootstrapFixture(t, db)
		result, err := f.operations.Submit(context.Background(), operation.Submission{
			Scope:          testScope,
			IdempotencyKey: "component-1",
			Kind:           operation.KindComponentOperation,
			Plan:           componentPlan(),
			Actor:          "operator@example",
			Effective:      "operator@example",
		})
		if err != nil {
			t.Fatalf("submit the component operation: %v", err)
		}

		if claimed := f.claim(t, testAgentA, testHost); claimed.HasWork {
			t.Fatalf("an agent claimed the component operation: %+v", claimed)
		}
		if n := f.count(t, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none for an agent", n)
		}

		held := f.claimManaged(t, testHost, result.Operation.ID)
		if !held.HasWork {
			t.Fatalf("the manager received no work: %+v", held)
		}
		if held.Step != "install" || held.Instance != "syn1" {
			t.Fatalf("claimed = %+v, want the component operation's step and role instance", held)
		}
		if held.Probe != effect.ProbeComponentInstalled {
			t.Fatalf("claimed probe = %q, want the adapter's declared probe", held.Probe)
		}
		if !attempt.ManagedKind(attempt.KindComponentOperation) {
			t.Fatal("a component operation is not a Manager-held kind")
		}
	})
}
