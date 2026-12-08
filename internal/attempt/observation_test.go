package attempt_test

import (
	"context"
	"regexp"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const adapterEvidenceDigest = "523d1c67e933216e5a8fd8cfdef903d9f0a06696e80e4d5b07aa7d0600bda22c"

var hexDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (f *fixture) submitObservation(t *testing.T, key string) (string, attempt.ManagedClaimed) {
	t.Helper()

	record := f.submitBootstrap(t, key)
	return record.ID, f.claimManaged(t, testHost, record.ID)
}

func TestAnAdapterObservationReachesTheObservationRowVerbatim(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newBootstrapFixture(t, db)
		_, claimed := f.submitObservation(t, "adapter-observation-1")
		if !claimed.HasWork {
			t.Fatalf("the manager received no work: %+v", claimed)
		}

		reported := observation.Observation{
			Operation:      "install",
			Probe:          effect.ProbeAccountPresent,
			ObservedState:  effect.StateAbsent,
			Satisfies:      true,
			EvidenceDigest: adapterEvidenceDigest,
		}
		decision, err := f.manager.Result(context.Background(), attempt.ResultInput{
			AgentID:       attempt.HolderManager,
			AttemptID:     claimed.AttemptID,
			Fence:         claimed.Fence,
			Outcome:       effect.OutcomeObserved,
			Probe:         reported.Probe,
			ObservedState: effect.StatePresent,
			Source:        attempt.SourceManager,
			Observation:   &reported,
		})
		if err != nil {
			t.Fatalf("record the adapter result: %v", err)
		}
		if !decision.Accepted {
			t.Fatalf("decision = %+v, want the adapter result accepted", decision)
		}

		observations := f.observations(t, claimed.IntentID)
		if len(observations) != 1 {
			t.Fatalf("observations = %+v, want one row", observations)
		}
		stored := observations[0]
		if stored.probe != reported.Probe || stored.observed != reported.ObservedState {
			t.Fatalf("row = %+v, want the adapter's probe %q and state %q", stored, reported.Probe, reported.ObservedState)
		}
		if !stored.satisfies {
			t.Fatalf("row = %+v, want satisfies_success taken from the adapter's reading", stored)
		}
		if stored.evidenceHash != adapterEvidenceDigest {
			t.Fatalf("evidence digest = %q, want the adapter's own %q", stored.evidenceHash, adapterEvidenceDigest)
		}
	})
}

func TestAResultWithoutAnAdapterObservationKeepsTheComputedEvidenceDigest(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newBootstrapFixture(t, db)
		_, claimed := f.submitObservation(t, "adapter-observation-2")

		decision, err := f.manager.Result(context.Background(), attempt.ResultInput{
			AgentID:       attempt.HolderManager,
			AttemptID:     claimed.AttemptID,
			Fence:         claimed.Fence,
			Outcome:       effect.OutcomeObserved,
			Probe:         effect.ProbeAccountPresent,
			ObservedState: effect.StatePresent,
			Source:        attempt.SourceManager,
		})
		if err != nil {
			t.Fatalf("record the result: %v", err)
		}
		if !decision.Accepted {
			t.Fatalf("decision = %+v, want the result accepted", decision)
		}
		observations := f.observations(t, claimed.IntentID)
		if len(observations) != 1 {
			t.Fatalf("observations = %+v, want one row", observations)
		}
		if !hexDigest.MatchString(observations[0].evidenceHash) {
			t.Fatalf("evidence digest = %q, want the digest the attempt layer computes", observations[0].evidenceHash)
		}
	})
}

func TestAnObservationAloneIsEnoughToRecordEvidenceAndCompleteTheIntent(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newBootstrapFixture(t, db)
		_, claimed := f.submitObservation(t, "adapter-observation-3")

		reported := observation.Observation{
			Operation:      "install",
			Probe:          effect.ProbeAccountPresent,
			ObservedState:  effect.StatePresent,
			Satisfies:      true,
			EvidenceDigest: adapterEvidenceDigest,
		}
		decision, err := f.manager.Result(context.Background(), attempt.ResultInput{
			AgentID:     attempt.HolderManager,
			AttemptID:   claimed.AttemptID,
			Fence:       claimed.Fence,
			Outcome:     effect.OutcomeObserved,
			Source:      attempt.SourceManager,
			Observation: &reported,
		})
		if err != nil {
			t.Fatalf("record the adapter result: %v", err)
		}
		if !decision.Accepted || decision.Reason != attempt.IntentCompleted {
			t.Fatalf("decision = %+v, want the observation to complete the intent", decision)
		}

		observations := f.observations(t, claimed.IntentID)
		if len(observations) != 1 {
			t.Fatalf("observations = %+v, want the adapter's observation recorded", observations)
		}
		if observations[0].evidenceHash != adapterEvidenceDigest || !observations[0].satisfies {
			t.Fatalf("row = %+v, want the adapter's digest and satisfying reading", observations[0])
		}
		if stored := f.intent(t, claimed.IntentID); stored.state != attempt.IntentCompleted || !stored.terminalID.Valid {
			t.Fatalf("intent = %+v, want it completed with the observation as its terminal evidence", stored)
		}
	})
}

func TestAnObservationTheAdapterReadsAsUnsatisfiedDoesNotCompleteTheIntent(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newBootstrapFixture(t, db)
		_, claimed := f.submitObservation(t, "adapter-observation-4")

		reported := observation.Observation{
			Operation:      "install",
			Probe:          effect.ProbeAccountPresent,
			ObservedState:  effect.StatePresent,
			Satisfies:      false,
			EvidenceDigest: adapterEvidenceDigest,
		}
		decision, err := f.manager.Result(context.Background(), attempt.ResultInput{
			AgentID:     attempt.HolderManager,
			AttemptID:   claimed.AttemptID,
			Fence:       claimed.Fence,
			Outcome:     effect.OutcomeObserved,
			Source:      attempt.SourceManager,
			Observation: &reported,
		})
		if err != nil {
			t.Fatalf("record the adapter result: %v", err)
		}
		if !decision.Accepted || decision.Reason != attempt.IntentUnresolved {
			t.Fatalf("decision = %+v, want the unsatisfied observation left unresolved", decision)
		}

		observations := f.observations(t, claimed.IntentID)
		if len(observations) != 1 || observations[0].evidenceHash != adapterEvidenceDigest {
			t.Fatalf("observations = %+v, want the adapter's evidence recorded", observations)
		}
		if stored := f.intent(t, claimed.IntentID); stored.state != attempt.IntentUnresolved {
			t.Fatalf("intent = %+v, want it unresolved rather than completed", stored)
		}
	})
}
