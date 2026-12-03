package attempt_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

func watermarkOf(t *testing.T, db *store.DB, agentID string) int64 {
	t.Helper()

	query := db.Rebind("SELECT evicted_through_seq FROM agent_watermark WHERE agent_id = ?")
	var watermark int64
	err := db.SQL().QueryRowContext(context.Background(), query, agentID).Scan(&watermark)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return -1
	case err != nil:
		t.Fatalf("read the agent buffer watermark: %v", err)
	}
	return watermark
}

func TestAWatermarkSeparatesNeverHappenedFromNoLongerHeld(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		ctx := context.Background()

		missing := attempt.ResultInput{
			AgentID:       testAgentB,
			AttemptID:     "attempt-never-issued",
			Fence:         1,
			Outcome:       effect.OutcomeObserved,
			Probe:         effect.ProbeUnitActive,
			ObservedState: effect.StateActive,
		}
		decision, err := f.manager.Result(ctx, missing)
		if err != nil {
			t.Fatalf("result for a never issued attempt: %v", err)
		}
		if decision.Reason != attempt.ReasonUnknownAttempt {
			t.Fatalf("reason = %s, want %s", decision.Reason, attempt.ReasonUnknownAttempt)
		}
		if watermark := watermarkOf(t, db, testAgentB); watermark != -1 {
			t.Fatalf("watermark = %d, want no stored watermark", watermark)
		}

		evicted := missing
		evicted.EvictedThroughSeq = 7
		decision, err = f.manager.Result(ctx, evicted)
		if err != nil {
			t.Fatalf("result for an evicted attempt: %v", err)
		}
		if decision.Reason != attempt.ReasonEvidenceEvicted {
			t.Fatalf("reason = %s, want %s", decision.Reason, attempt.ReasonEvidenceEvicted)
		}
		if watermark := watermarkOf(t, db, testAgentB); watermark != 7 {
			t.Fatalf("watermark = %d, want the reported 7", watermark)
		}

		later := missing
		decision, err = f.manager.Result(ctx, later)
		if err != nil {
			t.Fatalf("result without a repeated watermark: %v", err)
		}
		if decision.Reason != attempt.ReasonEvidenceEvicted {
			t.Fatalf("reason = %s, want the stored watermark to keep the answer", decision.Reason)
		}
		if watermark := watermarkOf(t, db, testAgentB); watermark != 7 {
			t.Fatalf("watermark = %d, want the reported 7 kept", watermark)
		}

		other := missing
		other.AgentID = testAgentA
		decision, err = f.manager.Result(ctx, other)
		if err != nil {
			t.Fatalf("result for another agent: %v", err)
		}
		if decision.Reason != attempt.ReasonUnknownAttempt {
			t.Fatalf("reason = %s, want %s for an agent without a watermark", decision.Reason, attempt.ReasonUnknownAttempt)
		}
	})
}

func TestADuplicateResultIsAcceptedWithoutASecondObservation(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		record := f.submit(t, "duplicate-result", singleTargetPlan())
		intent := intentOf(t, record)
		claimed := f.claim(t, testAgentA, testHost)
		if decided := f.ack(t, testAgentA, claimed); !decided.Accepted {
			t.Fatalf("ack = %+v, want accepted", decided)
		}

		observed := attempt.ResultInput{
			Outcome:       effect.OutcomeObserved,
			Probe:         effect.ProbeUnitActive,
			ObservedState: effect.StateActive,
		}
		first := f.result(t, testAgentA, claimed, observed)
		if !first.Accepted || first.Reason != attempt.IntentCompleted {
			t.Fatalf("first result = %+v, want completed", first)
		}
		second := f.result(t, testAgentA, claimed, observed)
		if !second.Accepted || second.Reason != attempt.ReasonAlreadyRecorded {
			t.Fatalf("second result = %+v, want already recorded", second)
		}

		if observations := f.observations(t, intent.ID); len(observations) != 1 {
			t.Fatalf("observations = %+v, want a single observation", observations)
		}
		if state := f.operationState(t, record.ID); state != attempt.IntentCompleted {
			t.Fatalf("operation state = %s, want completed", state)
		}
		if watermark := watermarkOf(t, db, testAgentA); watermark != -1 {
			t.Fatalf("watermark = %d, want no watermark for a result that evicted nothing", watermark)
		}
	})
}
