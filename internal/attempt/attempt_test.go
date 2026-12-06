package attempt_test

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	testAgentA = "agent-a"
	testAgentB = "agent-b"
	testHost   = "node-a.example.test"
	testScope  = "cluster-a"
	testEpoch  = int64(11)
)

type holdingEpoch struct{}

func (holdingEpoch) Holds() bool  { return true }
func (holdingEpoch) Value() int64 { return testEpoch }

type fixture struct {
	db         *store.DB
	engine     store.Engine
	operations *operation.Service
	manager    *attempt.Manager
}

func newFixture(t *testing.T, db *store.DB) *fixture {
	t.Helper()

	epoch := holdingEpoch{}
	derivation := declaredDerivation(t)
	operations, err := operation.New(operation.Options{DB: db, Epoch: epoch, Derivation: derivation})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}
	manager, err := attempt.New(attempt.Options{DB: db, Epoch: epoch, Lease: 30 * time.Second, Derivation: derivation})
	if err != nil {
		t.Fatalf("build the attempt manager: %v", err)
	}
	return &fixture{db: db, engine: db.Engine(), operations: operations, manager: manager}
}

func declaredDerivation(t *testing.T) privilege.Derivation {
	t.Helper()

	manifest, err := rolemanifest.Load("../../contracts/roles/starter-set.json", "../../contracts/roles/role-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the declared role manifest: %v", err)
	}
	return privilege.NewDerivation(manifest)
}

func (f *fixture) submit(t *testing.T, key string, plan operation.Plan) operation.Operation {
	t.Helper()

	result, err := f.operations.Submit(context.Background(), operation.Submission{
		Scope:          testScope,
		IdempotencyKey: key,
		Kind:           operation.Kind("restart"),
		Plan:           plan,
		Actor:          "operator@example",
		Effective:      "operator@example",
	})
	if err != nil {
		t.Fatalf("submit the operation: %v", err)
	}
	return result.Operation
}

func (f *fixture) claim(t *testing.T, agentID, host string) attempt.Claimed {
	t.Helper()

	claimed, err := f.manager.Claim(context.Background(), attempt.ClaimInput{AgentID: agentID, Host: host})
	if err != nil {
		t.Fatalf("claim as %s: %v", agentID, err)
	}
	return claimed
}

func (f *fixture) ack(t *testing.T, agentID string, claimed attempt.Claimed) attempt.Decision {
	t.Helper()

	decision, err := f.manager.Ack(context.Background(), agentID, claimed.AttemptID, claimed.Fence)
	if err != nil {
		t.Fatalf("ack as %s: %v", agentID, err)
	}
	return decision
}

func (f *fixture) result(t *testing.T, agentID string, claimed attempt.Claimed, input attempt.ResultInput) attempt.Decision {
	t.Helper()

	input.AgentID = agentID
	input.AttemptID = claimed.AttemptID
	input.Fence = claimed.Fence
	decision, err := f.manager.Result(context.Background(), input)
	if err != nil {
		t.Fatalf("result from %s: %v", agentID, err)
	}
	return decision
}

func (f *fixture) expireLease(t *testing.T, intentID string) {
	t.Helper()

	var query string
	if f.engine == store.EnginePostgres {
		query = "UPDATE target_intent SET lease_expires_at = CURRENT_TIMESTAMP(6) - INTERVAL '5 minutes' WHERE intent_id = ?"
	} else {
		query = "UPDATE target_intent SET lease_expires_at = DATE_SUB(CURRENT_TIMESTAMP(6), INTERVAL 5 MINUTE) WHERE intent_id = ?"
	}
	if _, err := f.db.SQL().ExecContext(context.Background(), f.db.Rebind(query), intentID); err != nil {
		t.Fatalf("expire the attempt lease: %v", err)
	}
}

type storedIntent struct {
	state          string
	fence          int64
	holder         sql.NullString
	attemptCount   int
	lastAttemptID  sql.NullString
	terminalID     sql.NullString
	leaseExpiresAt sql.NullTime
}

func (f *fixture) intent(t *testing.T, intentID string) storedIntent {
	t.Helper()

	query := f.db.Rebind("SELECT state, fence, holder, attempt_count, last_attempt_id, terminal_observation_id, lease_expires_at FROM target_intent WHERE intent_id = ?")
	var record storedIntent
	if err := f.db.SQL().QueryRowContext(context.Background(), query, intentID).Scan(
		&record.state, &record.fence, &record.holder, &record.attemptCount, &record.lastAttemptID, &record.terminalID, &record.leaseExpiresAt,
	); err != nil {
		t.Fatalf("read the target intent: %v", err)
	}
	return record
}

func (f *fixture) operationState(t *testing.T, operationID string) string {
	t.Helper()

	query := f.db.Rebind("SELECT state FROM operation WHERE operation_id = ?")
	var state string
	if err := f.db.SQL().QueryRowContext(context.Background(), query, operationID).Scan(&state); err != nil {
		t.Fatalf("read the operation state: %v", err)
	}
	return state
}

func (f *fixture) stepState(t *testing.T, stepID string) string {
	t.Helper()

	query := f.db.Rebind("SELECT state FROM operation_step WHERE step_id = ?")
	var state string
	if err := f.db.SQL().QueryRowContext(context.Background(), query, stepID).Scan(&state); err != nil {
		t.Fatalf("read the step state: %v", err)
	}
	return state
}

type storedAttempt struct {
	state       string
	refusalKind string
}

func (f *fixture) attemptState(t *testing.T, attemptID string) storedAttempt {
	t.Helper()

	query := f.db.Rebind("SELECT state, refusal_kind FROM attempt WHERE attempt_id = ?")
	var record storedAttempt
	if err := f.db.SQL().QueryRowContext(context.Background(), query, attemptID).Scan(&record.state, &record.refusalKind); err != nil {
		t.Fatalf("read the attempt: %v", err)
	}
	return record
}

type storedObservation struct {
	probe        string
	observed     string
	satisfies    bool
	terminal     bool
	evidenceHash string
	attemptID    sql.NullString
}

func (f *fixture) observations(t *testing.T, intentID string) []storedObservation {
	t.Helper()

	query := f.db.Rebind("SELECT attempt_id, probe, observed_state, satisfies_success, terminal, evidence_digest FROM observation WHERE intent_id = ? ORDER BY observed_at")
	rows, err := f.db.SQL().QueryContext(context.Background(), query, intentID)
	if err != nil {
		t.Fatalf("read the observations: %v", err)
	}
	defer func() { _ = rows.Close() }()

	found := make([]storedObservation, 0, 2)
	for rows.Next() {
		var record storedObservation
		var digest sql.NullString
		if err := rows.Scan(&record.attemptID, &record.probe, &record.observed, &record.satisfies, &record.terminal, &digest); err != nil {
			t.Fatalf("read an observation: %v", err)
		}
		record.evidenceHash = digest.String
		found = append(found, record)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the observations: %v", err)
	}
	return found
}

type storedAudit struct {
	action string
	epoch  int64
	detail string
}

func (f *fixture) audits(t *testing.T, action string) []storedAudit {
	t.Helper()

	query := f.db.Rebind("SELECT action, controller_epoch, detail FROM management_audit WHERE action = ? ORDER BY audit_id")
	rows, err := f.db.SQL().QueryContext(context.Background(), query, action)
	if err != nil {
		t.Fatalf("read the audit rows: %v", err)
	}
	defer func() { _ = rows.Close() }()

	found := make([]storedAudit, 0, 2)
	for rows.Next() {
		var record storedAudit
		var detail sql.NullString
		if err := rows.Scan(&record.action, &record.epoch, &detail); err != nil {
			t.Fatalf("read an audit row: %v", err)
		}
		record.detail = detail.String
		found = append(found, record)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the audit rows: %v", err)
	}
	return found
}

func (f *fixture) count(t *testing.T, query string, arguments ...any) int {
	t.Helper()

	var found int
	if err := f.db.SQL().QueryRowContext(context.Background(), f.db.Rebind(query), arguments...).Scan(&found); err != nil {
		t.Fatalf("count: %v", err)
	}
	return found
}

func singleTargetPlan() operation.Plan {
	return operation.Plan{Steps: []operation.Step{{
		Name: "restart-datanode",
		Targets: []operation.Target{{
			Ref:          "datanode/" + testHost + "/dn7",
			DesiredState: "running",
			Probe:        effect.ProbeUnitActive,
			EffectClass:  operation.EffectObserveFirst,
		}},
	}}}
}

func TestAClaimedAttemptCarriesTheUnitTheManifestDeclares(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		f.submit(t, "unit-1", operation.Plan{Steps: []operation.Step{
			{
				Name: "start-namenode",
				Targets: []operation.Target{{
					Ref:          "namenode/" + testHost + "/nn1",
					DesiredState: "running",
					Probe:        effect.ProbeUnitActive,
					EffectClass:  operation.EffectObserveFirst,
				}},
			},
			{
				Name:      "start-datanode",
				DependsOn: []string{"start-namenode"},
				Targets: []operation.Target{{
					Ref:          "datanode/" + testHost + "/dn7",
					DesiredState: "running",
					Probe:        effect.ProbeUnitActive,
					EffectClass:  operation.EffectObserveFirst,
				}},
			},
			{
				Name:      "transition-namenode",
				DependsOn: []string{"start-datanode"},
				Targets: []operation.Target{{
					Ref:          "namenode-transition-to-active/" + testHost + "/nn1",
					DesiredState: "running",
					Probe:        effect.ProbeActuatorResult,
					EffectClass:  operation.EffectObserveFirst,
				}},
			},
		}})

		claimed := map[string]attempt.Claimed{}
		for range 3 {
			work := f.claim(t, testAgentA, testHost)
			if !work.HasWork {
				t.Fatal("the operation carries work that no claim received")
			}
			claimed[work.TargetRef] = work
		}

		fixed := claimed["namenode/"+testHost+"/nn1"].Effect
		if fixed.Kind != effect.KindUnitStart || fixed.Unit != "odh-namenode-nn1.service" {
			t.Fatalf("fixed role effect = %+v, want the declared unit", fixed)
		}
		variable := claimed["datanode/"+testHost+"/dn7"].Effect
		if variable.Kind != effect.KindUnitStart || variable.Unit != "odh-datanode-dn7.service" {
			t.Fatalf("variable-count role effect = %+v, want the unit the declared wildcard admits", variable)
		}
		actuator := claimed["namenode-transition-to-active/"+testHost+"/nn1"].Effect
		if actuator.Kind != effect.KindActuatorStart || actuator.Unit != "odh-hdfs-actuator-namenode-transition-to-active@nn1.service" {
			t.Fatalf("native action effect = %+v, want the declared actuator unit", actuator)
		}
	})
}

func TestAnAttemptManagerThatDoesNotDeclareTheUnitDispatchesNothing(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		record := f.submit(t, "undeclared-1", singleTargetPlan())
		intent := intentOf(t, record)

		strict, err := attempt.New(attempt.Options{
			DB:         db,
			Epoch:      holdingEpoch{},
			Derivation: privilege.NewDerivation(rolemanifest.Manifest{}),
		})
		if err != nil {
			t.Fatalf("build the attempt manager: %v", err)
		}
		claimed, err := strict.Claim(context.Background(), attempt.ClaimInput{AgentID: testAgentA, Host: testHost})
		if err != nil {
			t.Fatalf("claim: %v", err)
		}
		if claimed.HasWork {
			t.Fatalf("claim = %+v, want no work for a unit no manifest declares", claimed)
		}
		if n := f.count(t, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none", n)
		}
		if stored := f.intent(t, intent.ID); stored.state != operation.StateNotRun || stored.fence != 0 {
			t.Fatalf("intent = %+v, want the untouched not_run intent", stored)
		}
		if rows := f.audits(t, "attempt_issue"); len(rows) != 0 {
			t.Fatalf("attempt_issue audits = %+v, want none", rows)
		}
	})
}

func intentOf(t *testing.T, record operation.Operation) operation.TargetIntent {
	t.Helper()

	if len(record.Steps) != 1 || len(record.Steps[0].Intents) != 1 {
		t.Fatalf("the operation carries %d steps, want one step with one target", len(record.Steps))
	}
	return record.Steps[0].Intents[0]
}

func TestTwoWorkersRaceForOneIntentAndExactlyOneWins(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		record := f.submit(t, "race-1", singleTargetPlan())
		intent := intentOf(t, record)

		agents := []string{testAgentA, testAgentB}
		claims := make([]attempt.Claimed, len(agents))
		errs := make([]error, len(agents))

		var start sync.WaitGroup
		var done sync.WaitGroup
		start.Add(1)
		done.Add(len(agents))
		for index, agent := range agents {
			go func(index int, agent string) {
				defer done.Done()
				start.Wait()
				claims[index], errs[index] = f.manager.Claim(context.Background(), attempt.ClaimInput{AgentID: agent, Host: testHost})
			}(index, agent)
		}
		start.Done()
		done.Wait()

		winners := 0
		winner := ""
		for index, claim := range claims {
			if errs[index] != nil {
				t.Fatalf("claim %d: %v", index, errs[index])
			}
			if claim.HasWork {
				winners++
				winner = agents[index]
			}
		}
		if winners != 1 {
			t.Fatalf("claims = %+v, want exactly one winner", claims)
		}

		stored := f.intent(t, intent.ID)
		if stored.state != attempt.IntentExecuting || stored.fence != 1 || stored.holder.String != winner {
			t.Fatalf("intent = %+v, want one executing claim at fence 1 held by %s", stored, winner)
		}
		if stored.attemptCount != 1 {
			t.Fatalf("attempt count = %d, want 1", stored.attemptCount)
		}
		if n := f.count(t, "SELECT count(*) FROM attempt WHERE intent_id = ?", intent.ID); n != 1 {
			t.Fatalf("attempts = %d, want exactly one", n)
		}
		if f.operationState(t, record.ID) != attempt.StateRunning {
			t.Fatalf("operation state = %s, want running", f.operationState(t, record.ID))
		}

		later := f.claim(t, testAgentB, testHost)
		if later.HasWork {
			t.Fatalf("a second claim took the held intent: %+v", later)
		}
	})
}

func TestClaimReadsOnlyTheHostItBelongsTo(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		f.submit(t, "host-1", singleTargetPlan())

		if claimed := f.claim(t, testAgentA, "other.example.test"); claimed.HasWork {
			t.Fatalf("a claim for another host took the intent: %+v", claimed)
		}
		if n := f.count(t, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none for an unclaimed intent", n)
		}
		if claimed := f.claim(t, testAgentA, testHost); !claimed.HasWork {
			t.Fatal("the owning host did not receive the intent")
		}
		if claimed := f.claim(t, testAgentA, testHost); claimed.HasWork {
			t.Fatal("a claim took work while the intent was executing")
		}
	})
}

func TestRenewalIsKeyedOnHolderAndFenceAndStopsWhenAuthorityIsGone(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		record := f.submit(t, "renew-1", singleTargetPlan())
		intent := intentOf(t, record)
		claimed := f.claim(t, testAgentA, testHost)
		if !claimed.HasWork {
			t.Fatal("the claim received no work")
		}

		first := f.intent(t, intent.ID)
		renewed, err := f.manager.RenewLease(context.Background(), testAgentA, claimed.AttemptID, claimed.Fence)
		if err != nil {
			t.Fatalf("renew the lease: %v", err)
		}
		if !renewed.Accepted || !renewed.LeaseExpiresAt.After(first.leaseExpiresAt.Time) {
			t.Fatalf("renewal = %+v, want a later expiry than %v", renewed, first.leaseExpiresAt.Time)
		}

		other, err := f.manager.RenewLease(context.Background(), testAgentB, claimed.AttemptID, claimed.Fence)
		if err != nil {
			t.Fatalf("renew as another agent: %v", err)
		}
		if other.Accepted || other.Reason != attempt.ReasonAuthorityLost {
			t.Fatalf("renewal by another agent = %+v, want authority_lost", other)
		}

		stale, err := f.manager.RenewLease(context.Background(), testAgentA, claimed.AttemptID, claimed.Fence+1)
		if err != nil {
			t.Fatalf("renew at another fence: %v", err)
		}
		if stale.Accepted || stale.Reason != attempt.ReasonUnknownAttempt {
			t.Fatalf("renewal at another fence = %+v, want unknown_attempt", stale)
		}

		f.expireLease(t, intent.ID)
		taken := f.claim(t, testAgentB, testHost)
		if !taken.HasWork || taken.Fence != claimed.Fence+1 {
			t.Fatalf("takeover = %+v, want a claim at fence %d", taken, claimed.Fence+1)
		}

		lost, err := f.manager.RenewLease(context.Background(), testAgentA, claimed.AttemptID, claimed.Fence)
		if err != nil {
			t.Fatalf("renew after the takeover: %v", err)
		}
		if lost.Accepted || lost.Reason != attempt.ReasonAuthorityLost {
			t.Fatalf("renewal after takeover = %+v, want authority_lost", lost)
		}
		if again := f.ack(t, testAgentA, claimed); again.Accepted {
			t.Fatalf("the earlier holder acknowledged after the takeover: %+v", again)
		}
	})
}

func TestATakeoverIncrementsTheFenceAndALateResultIsOnlyEvidence(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		record := f.submit(t, "takeover-1", singleTargetPlan())
		intent := intentOf(t, record)

		first := f.claim(t, testAgentA, testHost)
		if !first.HasWork {
			t.Fatal("the first claim received no work")
		}
		if decision := f.ack(t, testAgentA, first); !decision.Accepted {
			t.Fatalf("ack = %+v, want accepted", decision)
		}

		f.expireLease(t, intent.ID)
		swept, err := f.manager.SweepExpired(context.Background())
		if err != nil {
			t.Fatalf("sweep the expired lease: %v", err)
		}
		if swept < 1 {
			t.Fatalf("swept = %d, want the expired lease", swept)
		}
		if stored := f.intent(t, intent.ID); stored.state != attempt.IntentUnresolved {
			t.Fatalf("intent state = %s, want unresolved after the lease expired", stored.state)
		}
		if got := f.attemptState(t, first.AttemptID); got.state != attempt.AttemptAbandoned {
			t.Fatalf("attempt = %+v, want abandoned", got)
		}
		if rows := f.audits(t, "lease_expired"); len(rows) != 1 || rows[0].epoch != testEpoch {
			t.Fatalf("lease_expired audits = %+v, want one at epoch %d", rows, testEpoch)
		}
		if rows := f.audits(t, "attempt_abandoned"); len(rows) != 1 || rows[0].epoch != testEpoch {
			t.Fatalf("attempt_abandoned audits = %+v, want one at epoch %d", rows, testEpoch)
		}

		second := f.claim(t, testAgentB, testHost)
		if !second.HasWork || second.Fence != first.Fence+1 {
			t.Fatalf("takeover = %+v, want fence %d", second, first.Fence+1)
		}

		late := f.result(t, testAgentA, first, attempt.ResultInput{
			Outcome:       effect.OutcomeObserved,
			Probe:         effect.ProbeUnitActive,
			ObservedState: effect.StateActive,
		})
		if !late.Accepted || late.Reason != attempt.ReasonStaleFence {
			t.Fatalf("late result = %+v, want accepted as a stale fence", late)
		}
		if stored := f.intent(t, intent.ID); stored.state != attempt.IntentExecuting || stored.fence != second.Fence {
			t.Fatalf("intent = %+v, want the takeover untouched by the late result", stored)
		}

		observations := f.observations(t, intent.ID)
		if len(observations) != 1 {
			t.Fatalf("observations = %+v, want the late result recorded as evidence", observations)
		}
		if observations[0].terminal || observations[0].satisfies || observations[0].evidenceHash == "" {
			t.Fatalf("observation = %+v, want non-terminal evidence with a digest", observations[0])
		}
		if rows := f.audits(t, "stale_result"); len(rows) != 1 || rows[0].epoch != testEpoch {
			t.Fatalf("stale_result audits = %+v, want one at epoch %d", rows, testEpoch)
		}
		if rows := f.audits(t, "intent_completed"); len(rows) != 0 {
			t.Fatalf("intent_completed audits = %+v, want none", rows)
		}

		finished := f.result(t, testAgentB, second, attempt.ResultInput{
			Outcome:       effect.OutcomeObserved,
			Probe:         effect.ProbeUnitActive,
			ObservedState: effect.StateActive,
		})
		if !finished.Accepted || finished.Reason != attempt.IntentCompleted {
			t.Fatalf("result from the current fence = %+v, want completed", finished)
		}
		stored := f.intent(t, intent.ID)
		if stored.state != attempt.IntentCompleted || !stored.terminalID.Valid {
			t.Fatalf("intent = %+v, want a completed intent with a terminal observation", stored)
		}
	})
}

func TestCompletionRequiresASatisfyingObservationFromTheCurrentFence(t *testing.T) {
	cases := []struct {
		name    string
		input   attempt.ResultInput
		outcome string
	}{
		{
			name:    "a command success without the declared probe",
			input:   attempt.ResultInput{Outcome: effect.OutcomeObserved},
			outcome: attempt.IntentUnresolved,
		},
		{
			name: "an observation of another probe",
			input: attempt.ResultInput{
				Outcome:       effect.OutcomeObserved,
				Probe:         effect.ProbeUnitInactive,
				ObservedState: effect.StateActive,
			},
			outcome: attempt.IntentUnresolved,
		},
		{
			name: "an observation that does not satisfy the desired state",
			input: attempt.ResultInput{
				Outcome:       effect.OutcomeObserved,
				Probe:         effect.ProbeUnitActive,
				ObservedState: effect.StateInactive,
			},
			outcome: attempt.IntentUnresolved,
		},
		{
			name: "a satisfying observation",
			input: attempt.ResultInput{
				Outcome:       effect.OutcomeObserved,
				Probe:         effect.ProbeUnitActive,
				ObservedState: effect.StateActive,
			},
			outcome: attempt.IntentCompleted,
		},
	}

	for _, tc := range cases {
		storetest.Both(t, func(t *testing.T, db *store.DB) {
			f := newFixture(t, db)
			record := f.submit(t, "completion-"+tc.name, singleTargetPlan())
			intent := intentOf(t, record)
			claimed := f.claim(t, testAgentA, testHost)

			decision := f.result(t, testAgentA, claimed, tc.input)
			if !decision.Accepted {
				t.Fatalf("%s: result = %+v, want accepted", tc.name, decision)
			}
			stored := f.intent(t, intent.ID)
			if stored.state != tc.outcome {
				t.Fatalf("%s: intent state = %s, want %s", tc.name, stored.state, tc.outcome)
			}

			completed := f.audits(t, "intent_completed")
			switch tc.outcome {
			case attempt.IntentCompleted:
				if !stored.terminalID.Valid {
					t.Fatalf("%s: the completed intent carries no terminal observation", tc.name)
				}
				if len(completed) != 1 {
					t.Fatalf("%s: intent_completed audits = %d, want 1", tc.name, len(completed))
				}
				if f.operationState(t, record.ID) != attempt.IntentCompleted {
					t.Fatalf("%s: operation state = %s, want completed", tc.name, f.operationState(t, record.ID))
				}
				observations := f.observations(t, intent.ID)
				if len(observations) != 1 || !observations[0].terminal || !observations[0].satisfies {
					t.Fatalf("%s: observations = %+v, want one terminal satisfying observation", tc.name, observations)
				}
			default:
				if stored.terminalID.Valid {
					t.Fatalf("%s: the unresolved intent carries a terminal observation", tc.name)
				}
				if len(completed) != 0 {
					t.Fatalf("%s: intent_completed audits = %d, want none", tc.name, len(completed))
				}
				if f.operationState(t, record.ID) != attempt.IntentUnresolved {
					t.Fatalf("%s: operation state = %s, want unresolved", tc.name, f.operationState(t, record.ID))
				}
			}
			if f.attemptState(t, claimed.AttemptID).state != attempt.AttemptResultReceived {
				t.Fatalf("%s: attempt = %s, want result_received", tc.name, f.attemptState(t, claimed.AttemptID).state)
			}
		})
	}
}

func TestAnAttributableNativeFailureEndsFailedWithItsRefusalKind(t *testing.T) {
	kinds := []string{effect.RefusalPolicyRefused, effect.RefusalCommandFailed, effect.RefusalWrongTargetState}
	for _, kind := range kinds {
		storetest.Both(t, func(t *testing.T, db *store.DB) {
			f := newFixture(t, db)
			record := f.submit(t, "failure-"+kind, singleTargetPlan())
			intent := intentOf(t, record)
			claimed := f.claim(t, testAgentA, testHost)
			if decision := f.ack(t, testAgentA, claimed); !decision.Accepted {
				t.Fatalf("ack = %+v, want accepted", decision)
			}

			decision := f.result(t, testAgentA, claimed, attempt.ResultInput{
				Outcome:           effect.OutcomeFailed,
				RefusalKind:       kind,
				Probe:             effect.ProbeUnitActive,
				ObservedState:     effect.StateInactive,
				Operation:         "unit_start",
				MissingPrivileges: []string{"/usr/bin/systemctl start odh-hdfs-datanode.service"},
			})
			if !decision.Accepted || decision.Reason != attempt.IntentFailed {
				t.Fatalf("%s: result = %+v, want failed", kind, decision)
			}

			if stored := f.attemptState(t, claimed.AttemptID); stored.refusalKind != kind || stored.state != attempt.AttemptResultReceived {
				t.Fatalf("%s: attempt = %+v, want the refusal kind recorded", kind, stored)
			}
			if stored := f.intent(t, intent.ID); stored.state != attempt.IntentFailed {
				t.Fatalf("%s: intent state = %s, want failed", kind, stored.state)
			}
			if state := f.operationState(t, record.ID); state != attempt.IntentFailed {
				t.Fatalf("%s: operation state = %s, want failed", kind, state)
			}
			if state := f.stepState(t, record.Steps[0].ID); state != attempt.IntentFailed {
				t.Fatalf("%s: step state = %s, want failed", kind, state)
			}
			rows := f.audits(t, "intent_failed")
			if len(rows) != 1 || rows[0].epoch != testEpoch {
				t.Fatalf("%s: intent_failed audits = %+v, want one at epoch %d", kind, rows, testEpoch)
			}

			detail, err := f.operations.Get(context.Background(), testScope, record.ID)
			if err != nil {
				t.Fatalf("%s: read the operation: %v", kind, err)
			}
			exposed := detail.Steps[0].Intents[0]
			if exposed.State != attempt.IntentFailed {
				t.Fatalf("%s: the operation response reports %s, want failed", kind, exposed.State)
			}
			if len(exposed.Attempts) != 1 || exposed.Attempts[0].RefusalKind != kind {
				t.Fatalf("%s: the operation response attempts = %+v, want the refusal kind", kind, exposed.Attempts)
			}
		})
	}
}

func TestAResultWithoutAnAttributableKindChangesNoOutcome(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		record := f.submit(t, "unattributable-1", singleTargetPlan())
		intent := intentOf(t, record)
		claimed := f.claim(t, testAgentA, testHost)

		decision := f.result(t, testAgentA, claimed, attempt.ResultInput{Outcome: effect.OutcomeFailed})
		if decision.Accepted || decision.Reason != attempt.ReasonInvalidResult {
			t.Fatalf("unattributable failure = %+v, want invalid_result", decision)
		}
		if stored := f.intent(t, intent.ID); stored.state != attempt.IntentExecuting {
			t.Fatalf("intent state = %s, want executing", stored.state)
		}
		if rows := f.audits(t, "intent_failed"); len(rows) != 0 {
			t.Fatalf("intent_failed audits = %+v, want none", rows)
		}

		if decision := f.result(t, testAgentB, claimed, attempt.ResultInput{
			Outcome:       effect.OutcomeObserved,
			Probe:         effect.ProbeUnitActive,
			ObservedState: effect.StateActive,
		}); decision.Accepted {
			t.Fatalf("a result from another agent = %+v, want refused", decision)
		}
	})
}

func TestTerminalDerivationFollowsTheIntentsOfTheOperation(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		record := f.submit(t, "derive-1", operation.Plan{Steps: []operation.Step{
			{
				Name: "start-datanode",
				Targets: []operation.Target{{
					Ref:          "datanode/" + testHost + "/dn7",
					DesiredState: "running",
					Probe:        effect.ProbeUnitActive,
					EffectClass:  operation.EffectObserveFirst,
				}},
			},
			{
				Name:      "stop-nodemanager",
				DependsOn: []string{"start-datanode"},
				Targets: []operation.Target{{
					Ref:          "nodemanager/" + testHost + "/nm1",
					DesiredState: "stopped",
					Probe:        effect.ProbeUnitInactive,
					EffectClass:  operation.EffectObserveFirst,
				}},
			},
		}})

		datanode := record.Steps[0].Intents[0]
		nodemanager := record.Steps[1].Intents[0]
		claims := map[string]attempt.Claimed{}
		for range 2 {
			claimed := f.claim(t, testAgentA, testHost)
			if !claimed.HasWork {
				t.Fatal("the operation carries work that no claim received")
			}
			claims[claimed.IntentID] = claimed
		}

		if decision := f.result(t, testAgentA, claims[datanode.ID], attempt.ResultInput{
			Outcome:       effect.OutcomeObserved,
			Probe:         effect.ProbeUnitActive,
			ObservedState: effect.StateActive,
		}); !decision.Accepted || decision.Reason != attempt.IntentCompleted {
			t.Fatalf("result = %+v, want completed", decision)
		}
		if state := f.stepState(t, record.Steps[0].ID); state != attempt.IntentCompleted {
			t.Fatalf("first step state = %s, want completed", state)
		}
		if state := f.operationState(t, record.ID); state != attempt.StateRunning {
			t.Fatalf("operation state = %s, want running while work remains", state)
		}

		if decision := f.result(t, testAgentA, claims[nodemanager.ID], attempt.ResultInput{
			Outcome:           effect.OutcomeFailed,
			RefusalKind:       effect.RefusalCommandFailed,
			Probe:             effect.ProbeUnitInactive,
			ObservedState:     effect.StateActive,
			MissingPrivileges: []string{"/usr/bin/systemctl stop odh-yarn-nodemanager.service"},
		}); !decision.Accepted || decision.Reason != attempt.IntentFailed {
			t.Fatalf("second result = %+v, want failed", decision)
		}

		if state := f.stepState(t, record.Steps[1].ID); state != attempt.IntentFailed {
			t.Fatalf("second step state = %s, want failed", state)
		}
		if state := f.operationState(t, record.ID); state != attempt.IntentFailed {
			t.Fatalf("operation state = %s, want failed", state)
		}
		rows := f.audits(t, "attempt_issue")
		if len(rows) != 2 {
			t.Fatalf("attempt_issue audits = %d, want 2", len(rows))
		}
		for _, row := range rows {
			if row.epoch != testEpoch {
				t.Fatalf("attempt_issue audit = %+v, want epoch %d", row, testEpoch)
			}
		}
	})
}

func TestAnAcknowledgedAttemptIsAcknowledgedOnceAndOnlyByItsHolder(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		record := f.submit(t, "ack-1", singleTargetPlan())
		claimed := f.claim(t, testAgentA, testHost)

		if decision := f.ack(t, testAgentA, claimed); !decision.Accepted {
			t.Fatalf("ack = %+v, want accepted", decision)
		}
		if decision := f.ack(t, testAgentA, claimed); !decision.Accepted || decision.Reason != attempt.ReasonAlreadyRecorded {
			t.Fatalf("second ack = %+v, want already_recorded", decision)
		}
		if decision := f.ack(t, testAgentB, claimed); decision.Accepted {
			t.Fatalf("ack by another agent = %+v, want refused", decision)
		}

		stray, err := f.manager.Ack(context.Background(), testAgentA, "attempt_missing", 1)
		if err != nil {
			t.Fatalf("ack an unknown attempt: %v", err)
		}
		if stray.Accepted || stray.Reason != attempt.ReasonUnknownAttempt {
			t.Fatalf("ack of an unknown attempt = %+v, want unknown_attempt", stray)
		}
		if intent := intentOf(t, record); f.intent(t, intent.ID).fence != claimed.Fence {
			t.Fatal("an acknowledgement moved the fence")
		}
	})
}

type standbyEpoch struct{}

func (standbyEpoch) Holds() bool  { return false }
func (standbyEpoch) Value() int64 { return testEpoch }

func TestWithoutTheEpochNoAttemptIsCreated(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		record := f.submit(t, "epoch-1", singleTargetPlan())
		intent := intentOf(t, record)

		standby, err := attempt.New(attempt.Options{DB: db, Epoch: standbyEpoch{}, Derivation: declaredDerivation(t)})
		if err != nil {
			t.Fatalf("build the standby attempt manager: %v", err)
		}
		claimed, err := standby.Claim(context.Background(), attempt.ClaimInput{AgentID: testAgentA, Host: testHost})
		if err != nil {
			t.Fatalf("claim on standby: %v", err)
		}
		if claimed.HasWork || claimed.Reason != attempt.ReasonEpochNotHeld {
			t.Fatalf("standby claim = %+v, want epoch_not_held", claimed)
		}
		if n := f.count(t, "SELECT count(*) FROM attempt"); n != 0 {
			t.Fatalf("attempts = %d, want none", n)
		}
		if stored := f.intent(t, intent.ID); stored.state != operation.StateNotRun || stored.fence != 0 {
			t.Fatalf("intent = %+v, want the untouched not_run intent", stored)
		}
		if rows := f.audits(t, "attempt_issue"); len(rows) != 0 {
			t.Fatalf("attempt_issue audits = %+v, want none", rows)
		}
	})
}

func TestWithoutTheEpochNoAttemptIsAcknowledgedRenewedOrRecorded(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		record := f.submit(t, "epoch-2", singleTargetPlan())
		intent := intentOf(t, record)
		claimed := f.claim(t, testAgentA, testHost)
		held := f.intent(t, intent.ID)
		audits := f.count(t, "SELECT count(*) FROM management_audit")

		standby, err := attempt.New(attempt.Options{DB: db, Epoch: standbyEpoch{}, Derivation: declaredDerivation(t)})
		if err != nil {
			t.Fatalf("build the standby attempt manager: %v", err)
		}

		ack, err := standby.Ack(context.Background(), testAgentA, claimed.AttemptID, claimed.Fence)
		if err != nil {
			t.Fatalf("ack on standby: %v", err)
		}
		if ack.Accepted || ack.Reason != attempt.ReasonEpochNotHeld {
			t.Fatalf("standby ack = %+v, want epoch_not_held", ack)
		}

		renewal, err := standby.RenewLease(context.Background(), testAgentA, claimed.AttemptID, claimed.Fence)
		if err != nil {
			t.Fatalf("renew the lease on standby: %v", err)
		}
		if renewal.Accepted || renewal.Reason != attempt.ReasonEpochNotHeld {
			t.Fatalf("standby renewal = %+v, want epoch_not_held", renewal)
		}

		result, err := standby.Result(context.Background(), attempt.ResultInput{
			AgentID:       testAgentA,
			AttemptID:     claimed.AttemptID,
			Fence:         claimed.Fence,
			Outcome:       effect.OutcomeObserved,
			Probe:         effect.ProbeUnitActive,
			ObservedState: effect.StateActive,
		})
		if err != nil {
			t.Fatalf("result on standby: %v", err)
		}
		if result.Accepted || result.Reason != attempt.ReasonEpochNotHeld {
			t.Fatalf("standby result = %+v, want epoch_not_held", result)
		}

		if stored := f.attemptState(t, claimed.AttemptID); stored.state != attempt.AttemptIssued || stored.refusalKind != "" {
			t.Fatalf("attempt = %+v, want the untouched issued attempt", stored)
		}
		if stored := f.intent(t, intent.ID); stored.state != held.state || stored.fence != held.fence || stored.terminalID.Valid || !stored.leaseExpiresAt.Time.Equal(held.leaseExpiresAt.Time) {
			t.Fatalf("intent = %+v, want the untouched %+v", stored, held)
		}
		if observations := f.observations(t, intent.ID); len(observations) != 0 {
			t.Fatalf("observations = %+v, want none", observations)
		}
		if after := f.count(t, "SELECT count(*) FROM management_audit"); after != audits {
			t.Fatalf("audit rows = %d, want the %d already present", after, audits)
		}

		if decision := f.ack(t, testAgentA, claimed); !decision.Accepted {
			t.Fatalf("ack with the epoch held = %+v, want accepted", decision)
		}
	})
}
