package compat_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jayyu-asl/OpenDataHub/internal/api"
	"github.com/jayyu-asl/OpenDataHub/internal/attempt"
	"github.com/jayyu-asl/OpenDataHub/internal/compat"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/operation"
	"github.com/jayyu-asl/OpenDataHub/internal/privilege"
	"github.com/jayyu-asl/OpenDataHub/internal/rolemanifest"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
	"github.com/jayyu-asl/OpenDataHub/internal/store/storetest"
)

const (
	testManagerVersion = "2.0.0"
	testAgentVersion   = "1.0.0"
	testUnpaired       = "0.9.0"
	testEpoch          = int64(23)
	testScope          = "cluster-a"
	testHost           = "node-a.example.test"
	testActor          = "administrator@example"
)

type holdingEpoch struct{}

func (holdingEpoch) Holds() bool  { return true }
func (holdingEpoch) Value() int64 { return testEpoch }

type standbyEpoch struct{}

func (standbyEpoch) Holds() bool  { return false }
func (standbyEpoch) Value() int64 { return testEpoch }

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

type fixture struct {
	db         *store.DB
	service    *compat.Service
	clock      *clock
	attempts   *attempt.Manager
	operations *operation.Service
}

func declaredDerivation(t *testing.T) privilege.Derivation {
	t.Helper()

	manifest, err := rolemanifest.Load("../../contracts/roles/starter-set.json", "../../contracts/roles/role-manifest.schema.json")
	if err != nil {
		t.Fatalf("load the declared role manifest: %v", err)
	}
	return privilege.NewDerivation(manifest)
}

func newFixture(t *testing.T, db *store.DB) *fixture {
	t.Helper()

	epoch := holdingEpoch{}
	manager, err := attempt.New(attempt.Options{DB: db, Epoch: epoch, Lease: 30 * time.Second, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the attempt manager: %v", err)
	}
	operations, err := operation.New(operation.Options{DB: db, Epoch: epoch, Attempts: manager, Derivation: declaredDerivation(t)})
	if err != nil {
		t.Fatalf("build the operation service: %v", err)
	}

	f := &fixture{db: db, clock: &clock{now: time.Now().UTC()}, attempts: manager, operations: operations}
	f.service = f.restart(t)
	return f
}

func (f *fixture) restart(t *testing.T) *compat.Service {
	t.Helper()

	service, err := compat.New(compat.Options{
		DB:       f.db,
		Epoch:    holdingEpoch{},
		Attempts: f.attempts,
		Version:  testManagerVersion,
		Now:      f.clock.Now,
	})
	if err != nil {
		t.Fatalf("build the compatibility service: %v", err)
	}
	return service
}

func (f *fixture) start(t *testing.T, agentVersion string) compat.Transition {
	t.Helper()

	transition, err := f.service.Start(context.Background(), testActor, agentVersion)
	if err != nil {
		t.Fatalf("start the upgrade transition: %v", err)
	}
	return transition
}

func (f *fixture) evaluate(t *testing.T, agentVersion string) compat.Verdict {
	t.Helper()

	verdict, err := f.service.Evaluate(context.Background(), compat.Use{AgentVersion: agentVersion})
	if err != nil {
		t.Fatalf("evaluate the pairing for %s: %v", agentVersion, err)
	}
	return verdict
}

func (f *fixture) status(t *testing.T, service *compat.Service) compat.Transition {
	t.Helper()

	transition, err := service.Status(context.Background())
	if err != nil {
		t.Fatalf("read the upgrade transition: %v", err)
	}
	return transition
}

type storedTransition struct {
	state    string
	closedAt sql.NullTime
}

func (f *fixture) stored(t *testing.T, transitionID string) storedTransition {
	t.Helper()

	var record storedTransition
	query := f.db.Rebind("SELECT state, closed_at FROM upgrade_transition WHERE transition_id = ?")
	if err := f.db.SQL().QueryRowContext(context.Background(), query, transitionID).Scan(&record.state, &record.closedAt); err != nil {
		t.Fatalf("read the recorded upgrade transition: %v", err)
	}
	return record
}

type auditRow struct {
	action   string
	objectID string
	newState string
	epoch    int64
	detail   map[string]any
}

func audits(t *testing.T, db *store.DB, action string) []auditRow {
	t.Helper()

	rows, err := db.SQL().QueryContext(context.Background(), db.Rebind("SELECT action, object_id, new_state, controller_epoch, detail FROM management_audit WHERE action = ? ORDER BY audit_id"), action)
	if err != nil {
		t.Fatalf("read the %s audits: %v", action, err)
	}
	defer func() { _ = rows.Close() }()

	var found []auditRow
	for rows.Next() {
		var row auditRow
		var newState, detail sql.NullString
		if err := rows.Scan(&row.action, &row.objectID, &newState, &row.epoch, &detail); err != nil {
			t.Fatalf("read a %s audit: %v", action, err)
		}
		row.newState = newState.String
		row.detail = map[string]any{}
		if detail.Valid {
			if err := json.Unmarshal([]byte(detail.String), &row.detail); err != nil {
				t.Fatalf("decode a %s audit detail: %v", action, err)
			}
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the %s audits: %v", action, err)
	}
	return found
}

func count(t *testing.T, db *store.DB, query string, arguments ...any) int {
	t.Helper()

	var found int
	if err := db.SQL().QueryRowContext(context.Background(), db.Rebind(query), arguments...).Scan(&found); err != nil {
		t.Fatalf("count with %q: %v", query, err)
	}
	return found
}

func TestTheUpgradeWindowIsPersistedAndSurvivesARestart(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		transition := f.start(t, testAgentVersion)

		if transition.State != compat.StateOpen || transition.TransitionID == "" {
			t.Fatalf("transition = %+v, want an open transition", transition)
		}
		if transition.AgentVersion != testAgentVersion || transition.ManagerVersion != testManagerVersion {
			t.Fatalf("versions = %s/%s, want %s/%s", transition.AgentVersion, transition.ManagerVersion, testAgentVersion, testManagerVersion)
		}
		if window := transition.ExpiresAt.Sub(transition.StartedAt); window != compat.Window {
			t.Fatalf("window = %v, want %v", window, compat.Window)
		}

		rows := audits(t, db, compat.ActionStart)
		if len(rows) != 1 || rows[0].epoch != testEpoch || rows[0].newState != compat.StateOpen {
			t.Fatalf("transition_start audits = %+v, want one open transition at epoch %d", rows, testEpoch)
		}
		if rows[0].detail["agent_version"] != testAgentVersion || rows[0].detail["manager_version"] != testManagerVersion {
			t.Fatalf("transition_start detail = %+v", rows[0].detail)
		}

		restarted := f.restart(t)
		after := f.status(t, restarted)
		if after.TransitionID != transition.TransitionID {
			t.Fatalf("transition id after the restart = %s, want %s", after.TransitionID, transition.TransitionID)
		}
		if !after.StartedAt.Equal(transition.StartedAt) || !after.ExpiresAt.Equal(transition.ExpiresAt) {
			t.Fatalf("window after the restart = %v..%v, want %v..%v", after.StartedAt, after.ExpiresAt, transition.StartedAt, transition.ExpiresAt)
		}
		if after.State != compat.StateOpen {
			t.Fatalf("state after the restart = %s, want open", after.State)
		}
	})
}

func TestOnlyOneUpgradeTransitionIsOpenAtATime(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		transition := f.start(t, testAgentVersion)

		if _, err := f.service.Start(context.Background(), testActor, "1.0.1"); !errors.Is(err, compat.ErrTransitionOpen) {
			t.Fatalf("second start = %v, want ErrTransitionOpen", err)
		}

		recorded := f.stored(t, transition.TransitionID)
		if recorded.state != compat.StateOpen {
			t.Fatalf("state = %s, want open", recorded.state)
		}
		if n := count(t, db, "SELECT count(*) FROM upgrade_transition"); n != 1 {
			t.Fatalf("transitions = %d, want one", n)
		}
	})
}

func TestANewStartRetiresAnExpiredWindow(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		expired := f.start(t, testAgentVersion)

		f.clock.now = expired.ExpiresAt.Add(time.Minute)
		if verdict := f.evaluate(t, testAgentVersion); verdict.Reason != compat.ReasonCompatibilityExpired {
			t.Fatalf("evaluation after the window = %+v, want %s", verdict, compat.ReasonCompatibilityExpired)
		}

		recorded := f.stored(t, expired.TransitionID)
		if recorded.state != compat.StateExpired {
			t.Fatalf("state = %s, want expired", recorded.state)
		}

		next := f.start(t, testUnpaired)
		if next.State != compat.StateOpen || next.AgentVersion != testUnpaired {
			t.Fatalf("second transition = %+v, want a new open window", next)
		}
		if f.stored(t, expired.TransitionID).state != compat.StateExpired {
			t.Fatal("the new start revived the expired transition")
		}

		f.clock.now = time.Now().UTC()
		if verdict := f.evaluate(t, testUnpaired); verdict.Kind != compat.KindCompatibility {
			t.Fatalf("evaluation of the new pair = %+v, want compatibility", verdict)
		}
	})
}

func TestAStartRetiresAWindowThatLapsedWithoutAnAgent(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		lapsed := f.start(t, testAgentVersion)

		lapsedAt := "UPDATE upgrade_transition SET started_at = CURRENT_TIMESTAMP(6) - INTERVAL '5 hours' WHERE transition_id = ?"
		if db.Engine() == store.EngineMySQL {
			lapsedAt = "UPDATE upgrade_transition SET started_at = DATE_SUB(CURRENT_TIMESTAMP(6), INTERVAL 5 HOUR) WHERE transition_id = ?"
		}
		if _, err := db.SQL().ExecContext(context.Background(), db.Rebind(lapsedAt), lapsed.TransitionID); err != nil {
			t.Fatalf("move the window into the past: %v", err)
		}

		next := f.start(t, testUnpaired)
		if next.State != compat.StateOpen {
			t.Fatalf("second transition = %+v, want an open window", next)
		}
		if f.stored(t, lapsed.TransitionID).state != compat.StateExpired {
			t.Fatal("the lapsed transition is still open")
		}
		rows := audits(t, db, compat.ActionExpired)
		if len(rows) != 1 || rows[0].objectID != lapsed.TransitionID || rows[0].newState != compat.StateExpired {
			t.Fatalf("transition_expired audits = %+v, want the lapsed transition", rows)
		}
		if n := count(t, db, "SELECT count(*) FROM upgrade_transition WHERE state = 'open'"); n != 1 {
			t.Fatalf("open transitions = %d, want one", n)
		}
	})
}

func TestAStartRefusesTheManagerVersionAndAnEmptyAgentVersion(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)

		if _, err := f.service.Start(context.Background(), testActor, testManagerVersion); !errors.Is(err, compat.ErrPairSupported) {
			t.Fatalf("start with the manager version = %v, want ErrPairSupported", err)
		}
		_, err := f.service.Start(context.Background(), testActor, "   ")
		var denial *api.Denial
		if !errors.As(err, &denial) || denial.Code != api.CodeInvalidRequest || denial.Params["field"] != "agent_version" {
			t.Fatalf("start without an agent version = %v, want invalid_request", err)
		}

		standby, err := compat.New(compat.Options{DB: db, Epoch: standbyEpoch{}, Version: testManagerVersion, Now: f.clock.Now})
		if err != nil {
			t.Fatalf("build the standby compatibility service: %v", err)
		}
		_, err = standby.Start(context.Background(), testActor, testAgentVersion)
		if !errors.As(err, &denial) || denial.Code != api.CodeForbidden || denial.Params["reason"] != compat.ReasonEpochNotHeld {
			t.Fatalf("start on a standby = %v, want forbidden epoch_not_held", err)
		}
		if n := count(t, db, "SELECT count(*) FROM upgrade_transition"); n != 0 {
			t.Fatalf("transitions = %d, want none", n)
		}
	})
}

func TestTheWindowEndsFourHoursAfterThePersistedStart(t *testing.T) {
	cases := []struct {
		name   string
		offset time.Duration
		kind   string
		reason string
		state  string
	}{
		{name: "three hours fifty nine minutes", offset: -time.Minute, kind: compat.KindCompatibility, state: compat.StateOpen},
		{name: "four hours", offset: 0, kind: compat.KindRefused, reason: compat.ReasonCompatibilityExpired, state: compat.StateExpired},
		{name: "four hours one minute", offset: time.Minute, kind: compat.KindRefused, reason: compat.ReasonCompatibilityExpired, state: compat.StateExpired},
	}

	for _, tc := range cases {
		storetest.Both(t, func(t *testing.T, db *store.DB) {
			f := newFixture(t, db)
			transition := f.start(t, testAgentVersion)

			f.clock.now = transition.ExpiresAt.Add(tc.offset)
			verdict := f.evaluate(t, testAgentVersion)
			if verdict.Kind != tc.kind || verdict.Reason != tc.reason {
				t.Fatalf("%s: verdict = %+v, want %s %s", tc.name, verdict, tc.kind, tc.reason)
			}

			recorded := f.stored(t, transition.TransitionID)
			if recorded.state != tc.state {
				t.Fatalf("%s: state = %s, want %s", tc.name, recorded.state, tc.state)
			}
			if tc.state == compat.StateExpired && !recorded.closedAt.Valid {
				t.Fatalf("%s: the expired transition carries no closed_at", tc.name)
			}

			rows := audits(t, db, compat.ActionExpired)
			switch tc.state {
			case compat.StateExpired:
				if len(rows) != 1 || rows[0].newState != compat.StateExpired || rows[0].epoch != testEpoch {
					t.Fatalf("%s: transition_expired audits = %+v, want one at epoch %d", tc.name, rows, testEpoch)
				}
				again := f.evaluate(t, testAgentVersion)
				if again.Kind != compat.KindRefused {
					t.Fatalf("%s: a second evaluation = %+v, want refused", tc.name, again)
				}
				if n := len(audits(t, db, compat.ActionExpired)); n != 1 {
					t.Fatalf("%s: transition_expired audits = %d, want one", tc.name, n)
				}
			default:
				if len(rows) != 0 {
					t.Fatalf("%s: transition_expired audits = %+v, want none", tc.name, rows)
				}
			}
		})
	}
}

func TestAnUnsupportedPairIsRefusedAndNeverPaired(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)

		absent := f.evaluate(t, testAgentVersion)
		if absent.Kind != compat.KindRefused || absent.Reason != compat.ReasonTransitionAbsent {
			t.Fatalf("evaluation without a transition = %+v, want transition_absent", absent)
		}

		f.start(t, testAgentVersion)

		normal := f.evaluate(t, testManagerVersion)
		if normal.Kind != compat.KindNormal {
			t.Fatalf("the manager version evaluated to %+v, want normal", normal)
		}

		unpaired := f.evaluate(t, testUnpaired)
		if unpaired.Kind != compat.KindRefused || unpaired.Reason != compat.ReasonPairUnsupported {
			t.Fatalf("an undeclared version evaluated to %+v, want pair_unsupported", unpaired)
		}

		admitted := f.evaluate(t, testAgentVersion)
		if admitted.Kind != compat.KindCompatibility || admitted.TransitionID == "" {
			t.Fatalf("the declared version evaluated to %+v, want compatibility", admitted)
		}

		if err := f.service.RecordAcceptedUse(context.Background(), admitted, "agent-1", testScope, "agent_hello"); err != nil {
			t.Fatalf("record the admitted use: %v", err)
		}
		rows := audits(t, db, compat.ActionAccepted)
		if len(rows) != 1 || rows[0].newState != compat.StateAccepted || rows[0].epoch != testEpoch {
			t.Fatalf("compatibility_accepted audits = %+v, want one at epoch %d", rows, testEpoch)
		}
		if rows[0].objectID != admitted.TransitionID || rows[0].detail["agent_version"] != testAgentVersion {
			t.Fatalf("compatibility_accepted audit = %+v", rows[0])
		}

		if err := f.service.RecordAcceptedUse(context.Background(), unpaired, "agent-1", testScope, "agent_hello"); err != nil {
			t.Fatalf("record a refused use: %v", err)
		}
		if n := len(audits(t, db, compat.ActionAccepted)); n != 1 {
			t.Fatalf("compatibility_accepted audits = %d, want the refused use unrecorded", n)
		}
	})
}

func TestExpiryReconcilesOutstandingWorkIntoTheStatus(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		f := newFixture(t, db)
		transition := f.start(t, testAgentVersion)

		result, err := f.operations.Submit(context.Background(), operation.Submission{
			Scope:          testScope,
			IdempotencyKey: "upgrade-window-1",
			Kind:           operation.Kind("restart"),
			Plan: operation.Plan{Steps: []operation.Step{{
				Name: "start-datanode",
				Targets: []operation.Target{{
					Ref:          "datanode/" + testHost + "/dn7",
					DesiredState: "running",
					Probe:        effect.ProbeUnitActive,
					EffectClass:  operation.EffectObserveFirst,
				}},
			}}},
			Actor:     testActor,
			Effective: testActor,
		})
		if err != nil {
			t.Fatalf("submit the operation: %v", err)
		}
		intentID := result.Operation.Steps[0].Intents[0].ID

		claimed, err := f.attempts.Claim(context.Background(), attempt.ClaimInput{AgentID: "agent-old", Host: testHost})
		if err != nil {
			t.Fatalf("claim the intent: %v", err)
		}
		if !claimed.HasWork {
			t.Fatal("the claim received no work")
		}

		inside := f.status(t, f.service)
		if inside.Unresolved.Intents != 1 || inside.Unresolved.Attempts != 1 {
			t.Fatalf("unresolved inside the window = %+v, want one intent and one attempt", inside.Unresolved)
		}

		query := "UPDATE target_intent SET lease_expires_at = CURRENT_TIMESTAMP(6) - INTERVAL '5 minutes' WHERE intent_id = ?"
		if db.Engine() == store.EngineMySQL {
			query = "UPDATE target_intent SET lease_expires_at = DATE_SUB(CURRENT_TIMESTAMP(6), INTERVAL 5 MINUTE) WHERE intent_id = ?"
		}
		if _, err := db.SQL().ExecContext(context.Background(), db.Rebind(query), intentID); err != nil {
			t.Fatalf("expire the attempt lease: %v", err)
		}

		f.clock.now = transition.ExpiresAt
		verdict := f.evaluate(t, testAgentVersion)
		if verdict.Kind != compat.KindRefused || verdict.Reason != compat.ReasonCompatibilityExpired {
			t.Fatalf("evaluation at expiry = %+v, want compatibility_expired", verdict)
		}

		var intentState, attemptState string
		if err := db.SQL().QueryRowContext(context.Background(), db.Rebind("SELECT state FROM target_intent WHERE intent_id = ?"), intentID).Scan(&intentState); err != nil {
			t.Fatalf("read the target intent: %v", err)
		}
		if err := db.SQL().QueryRowContext(context.Background(), db.Rebind("SELECT state FROM attempt WHERE attempt_id = ?"), claimed.AttemptID).Scan(&attemptState); err != nil {
			t.Fatalf("read the attempt: %v", err)
		}
		if intentState != attempt.IntentUnresolved {
			t.Fatalf("intent state = %s, want unresolved after the sweep", intentState)
		}
		if attemptState != attempt.AttemptAbandoned {
			t.Fatalf("attempt state = %s, want abandoned after the sweep", attemptState)
		}

		after := f.status(t, f.service)
		if after.State != compat.StateExpired {
			t.Fatalf("state = %s, want expired", after.State)
		}
		if after.Unresolved.Intents != 1 || after.Unresolved.Attempts != 0 {
			t.Fatalf("unresolved after the sweep = %+v, want the unresolved intent only", after.Unresolved)
		}
	})
}

func TestARecordedExpiryIsNeverOverruledByAClockInsideTheWindow(t *testing.T) {
	storetest.Both(t, func(t *testing.T, db *store.DB) {
		ctx := context.Background()
		f := newFixture(t, db)
		transition := f.start(t, testAgentVersion)

		f.clock.now = transition.ExpiresAt.Add(time.Minute)
		if verdict := f.evaluate(t, testAgentVersion); verdict.Reason != compat.ReasonCompatibilityExpired {
			t.Fatalf("verdict at the controlled expiry = %+v, want %s", verdict, compat.ReasonCompatibilityExpired)
		}
		if recorded := f.stored(t, transition.TransitionID); recorded.state != compat.StateExpired {
			t.Fatalf("state = %s, want expired", recorded.state)
		}

		persisted, err := compat.New(compat.Options{DB: db, Epoch: holdingEpoch{}, Attempts: f.attempts, Version: testManagerVersion})
		if err != nil {
			t.Fatalf("build the compatibility service on the database clock: %v", err)
		}
		now, err := db.Now(ctx)
		if err != nil {
			t.Fatalf("read the database clock: %v", err)
		}
		if !now.Before(transition.ExpiresAt) {
			t.Fatalf("the database clock %s already passed the window end %s", now, transition.ExpiresAt)
		}

		verdict, err := persisted.Evaluate(ctx, compat.Use{AgentVersion: testAgentVersion})
		if err != nil {
			t.Fatalf("evaluate on the database clock: %v", err)
		}
		if verdict.Kind != compat.KindRefused || verdict.Reason != compat.ReasonCompatibilityExpired {
			t.Fatalf("a recorded expiry inside the window = %+v, want %s", verdict, compat.ReasonCompatibilityExpired)
		}
		if n := len(audits(t, db, compat.ActionExpired)); n != 1 {
			t.Fatalf("transition_expired audits = %d, want the single recorded expiry", n)
		}
		if recorded := f.stored(t, transition.TransitionID); recorded.state != compat.StateExpired {
			t.Fatalf("state = %s after the refusal, want expired", recorded.state)
		}
	})
}
