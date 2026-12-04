package attempt_test

import (
	"context"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const bootstrapKind = operation.Kind(attempt.KindHostBootstrap)

func bootstrapPlan() operation.Plan {
	return operation.Plan{Steps: []operation.Step{
		{
			Name: "principals",
			Targets: []operation.Target{{
				Ref:          "agent/" + testHost + "/principals",
				DesiredState: "present",
				Probe:        "account_present",
				EffectClass:  operation.EffectNonRetryable,
			}},
		},
		{
			Name:      "directories",
			DependsOn: []string{"principals"},
			Targets: []operation.Target{{
				Ref:          "agent/" + testHost + "/directories",
				DesiredState: "present",
				Probe:        "path_present",
				EffectClass:  operation.EffectNonRetryable,
			}},
		},
	}}
}

func newBootstrapFixture(t *testing.T, db *store.DB) *fixture {
	t.Helper()

	epoch := holdingEpoch{}
	manager, err := attempt.New(attempt.Options{DB: db, Epoch: epoch, Lease: 30 * time.Second})
	if err != nil {
		t.Fatalf("build the attempt manager: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: epoch, Attempts: manager})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	return &fixture{db: db, engine: db.Engine(), operations: operations, manager: manager}
}

func (f *fixture) submitBootstrap(t *testing.T, key string) operation.Operation {
	t.Helper()

	result, err := f.operations.Submit(context.Background(), operation.Submission{
		Scope:          testScope,
		IdempotencyKey: key,
		Kind:           bootstrapKind,
		Plan:           bootstrapPlan(),
		Actor:          "operator@example",
		Effective:      "operator@example",
	})
	if err != nil {
		t.Fatalf("submit the bootstrap operation: %v", err)
	}
	return result.Operation
}

func (f *fixture) claimManaged(t *testing.T, host, operationID string) attempt.ManagedClaimed {
	t.Helper()

	claimed, err := f.manager.ClaimManaged(context.Background(), attempt.ManagedClaimInput{
		Holder:      attempt.HolderManager,
		Host:        host,
		OperationID: operationID,
	})
	if err != nil {
		t.Fatalf("claim as the manager: %v", err)
	}
	return claimed
}

func TestTheManagerHoldsABootstrapAttemptUnderItsOwnFenceAndLease(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newBootstrapFixture(t, db)
		record := f.submitBootstrap(t, "bootstrap-1")

		claimed := f.claimManaged(t, testHost, record.ID)
		if !claimed.HasWork {
			t.Fatalf("the manager received no work: %+v", claimed)
		}
		if claimed.TargetRef != "agent/"+testHost+"/principals" {
			t.Fatalf("claimed target = %q, want the first step of the plan", claimed.TargetRef)
		}
		if claimed.Fence < 1 || claimed.LeaseExpiresAt.IsZero() {
			t.Fatalf("claimed attempt = %+v, want a fence and a lease", claimed)
		}

		intent := f.intent(t, claimed.IntentID)
		if intent.holder.String != attempt.HolderManager || intent.state != attempt.IntentExecuting {
			t.Fatalf("intent = %+v, want the manager holding an executing intent", intent)
		}
		if n := f.count(t, "SELECT count(*) FROM attempt"); n != 1 {
			t.Fatalf("attempts = %d, want the single bootstrap attempt", n)
		}
		if n := f.count(t, "SELECT count(*) FROM management_audit WHERE action = 'attempt_issue'"); n != 1 {
			t.Fatalf("attempt_issue audit rows = %d, want one", n)
		}
	})
}

func TestAnAgentIsNeverGivenABootstrapIntent(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newBootstrapFixture(t, db)
		record := f.submitBootstrap(t, "bootstrap-2")

		if claimed := f.claim(t, testAgentA, testHost); claimed.HasWork {
			t.Fatalf("an agent claimed the bootstrap intent: %+v", claimed)
		}
		if n := f.count(t, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none for an agent", n)
		}
		if claimed := f.claimManaged(t, testHost, record.ID); !claimed.HasWork {
			t.Fatal("the manager did not receive the bootstrap intent an agent was refused")
		}
	})
}

func TestTheManagerClaimsNothingWithoutAnApprovedRecord(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newBootstrapFixture(t, db)

		if claimed := f.claimManaged(t, testHost, "op_missing"); claimed.HasWork {
			t.Fatalf("a claim without an operation took work: %+v", claimed)
		}
		if n := f.count(t, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none", n)
		}

		record := f.submitBootstrap(t, "bootstrap-3")
		if _, err := f.operations.Cancel(context.Background(), operation.CancelInput{
			Scope:       testScope,
			OperationID: record.ID,
			Actor:       "operator@example",
			Effective:   "operator@example",
		}); err != nil {
			t.Fatalf("cancel the operation: %v", err)
		}

		if claimed := f.claimManaged(t, testHost, record.ID); claimed.HasWork {
			t.Fatalf("a cancelled operation yielded work: %+v", claimed)
		}
		if n := f.count(t, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none for a cancelled operation", n)
		}
	})
}

func TestTheManagerRecordsItsOwnObservationSource(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newBootstrapFixture(t, db)
		record := f.submitBootstrap(t, "bootstrap-4")
		claimed := f.claimManaged(t, testHost, record.ID)

		decision, err := f.manager.Result(context.Background(), attempt.ResultInput{
			AgentID:       attempt.HolderManager,
			AttemptID:     claimed.AttemptID,
			Fence:         claimed.Fence,
			Outcome:       "observed",
			Probe:         "account_present",
			ObservedState: "present",
			Source:        attempt.SourceManager,
		})
		if err != nil {
			t.Fatalf("record the manager result: %v", err)
		}
		if !decision.Accepted || decision.Reason != attempt.IntentCompleted {
			t.Fatalf("decision = %+v, want a completed intent", decision)
		}

		var source string
		query := f.db.Rebind("SELECT source FROM observation WHERE attempt_id = ?")
		if err := f.db.SQL().QueryRowContext(context.Background(), query, claimed.AttemptID).Scan(&source); err != nil {
			t.Fatalf("read the observation: %v", err)
		}
		if source != attempt.SourceManager {
			t.Fatalf("observation source = %q, want %q", source, attempt.SourceManager)
		}
	})
}

const rolePreparationKind = operation.Kind(attempt.KindHostRolePreparation)

func rolePreparationPlan() operation.Plan {
	return operation.Plan{Steps: []operation.Step{
		{
			Name: "accounts/namenode/cluster-a-namenode-nn1",
			Targets: []operation.Target{{
				Ref:          "namenode/" + testHost + "/cluster-a-namenode-nn1",
				DesiredState: "present",
				Probe:        "account_present",
				EffectClass:  operation.EffectNonRetryable,
			}},
		},
		{
			Name:      "paths/namenode/cluster-a-namenode-nn1",
			DependsOn: []string{"accounts/namenode/cluster-a-namenode-nn1"},
			Targets: []operation.Target{{
				Ref:          "namenode/" + testHost + "/cluster-a-namenode-nn1",
				DesiredState: "present",
				Probe:        "path_present",
				EffectClass:  operation.EffectNonRetryable,
			}},
		},
	}}
}

func (f *fixture) submitRolePreparation(t *testing.T, key string) operation.Operation {
	t.Helper()

	result, err := f.operations.Submit(context.Background(), operation.Submission{
		Scope:          testScope,
		IdempotencyKey: key,
		Kind:           rolePreparationKind,
		Plan:           rolePreparationPlan(),
		Actor:          "operator@example",
		Effective:      "operator@example",
	})
	if err != nil {
		t.Fatalf("submit the role preparation operation: %v", err)
	}
	return result.Operation
}

func TestTheManagerHoldsARolePreparationAttemptAndNamesItsStep(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newBootstrapFixture(t, db)
		record := f.submitRolePreparation(t, "role-preparation-1")

		claimed := f.claimManaged(t, testHost, record.ID)
		if !claimed.HasWork {
			t.Fatalf("the manager received no work: %+v", claimed)
		}
		if claimed.Step != "accounts/namenode/cluster-a-namenode-nn1" {
			t.Fatalf("claimed step = %q, want the accounts step of the placed role", claimed.Step)
		}
		if claimed.Service != "namenode" || claimed.Instance != "cluster-a-namenode-nn1" {
			t.Fatalf("claimed target = %+v, want the placed role and its role instance id", claimed)
		}
	})
}

func TestAnAgentIsNeverGivenARolePreparationIntent(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newBootstrapFixture(t, db)
		record := f.submitRolePreparation(t, "role-preparation-2")

		if claimed := f.claim(t, testAgentA, testHost); claimed.HasWork {
			t.Fatalf("an agent claimed the role preparation intent: %+v", claimed)
		}
		if n := f.count(t, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none for an agent", n)
		}
		if claimed := f.claimManaged(t, testHost, record.ID); !claimed.HasWork {
			t.Fatal("the manager did not receive the role preparation intent an agent was refused")
		}
	})
}
