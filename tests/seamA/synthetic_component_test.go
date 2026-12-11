package seama_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/jayyu-asl/OpenDataHub/internal/adapter"
	"github.com/jayyu-asl/OpenDataHub/internal/effect"
	"github.com/jayyu-asl/OpenDataHub/internal/observation"
	"github.com/jayyu-asl/OpenDataHub/internal/store"
)

const operationStateCompleted = "completed"

func submitComponentOperation(t *testing.T, f *componentFixture, token, hostID, key string, operation adapter.Operation) apiResponse {
	t.Helper()

	return submit(t, f.fixture, token, componentOperationsPath(clusterA, hostID, componentService, componentRole, componentInstance), map[string]any{
		"idempotency_key": key,
		"operation":       string(operation),
	})
}

func runComponentOperation(t *testing.T, f *componentFixture, token, hostID, operationID string) apiResponse {
	t.Helper()

	response := f.do(t, newClient(t), http.MethodPost, componentExecutionPath(clusterA, hostID, componentService, componentRole, componentInstance, operationID), nil, bearer(token))
	if response.Status != http.StatusOK {
		t.Fatalf("run = %d (%s)", response.Status, response.Raw)
	}
	return response
}

func readComponentOperation(t *testing.T, f *componentFixture, token, hostID, operationID string) map[string]any {
	t.Helper()

	response := read(t, f.fixture, token, componentOperationPath(clusterA, hostID, componentService, componentRole, componentInstance, operationID))
	if response.Status != http.StatusOK {
		t.Fatalf("read = %d (%s)", response.Status, response.Raw)
	}
	return response.Body
}

type recordedObservation struct {
	Source           string
	Probe            string
	ObservedState    string
	SatisfiesSuccess bool
	EvidenceDigest   string
	AttemptState     string
	EffectClass      string
	DesiredState     string
	TargetProbe      string
	IntentState      string
}

func componentObservations(t *testing.T, db *store.DB, operationID string) []recordedObservation {
	t.Helper()

	query := store.Bind(db.Engine(), `SELECT o.source, o.probe, o.observed_state, o.satisfies_success, o.evidence_digest,
       a.state, t.effect_class, t.desired_state, t.success_probe, t.state
FROM observation o
JOIN attempt a ON a.attempt_id = o.attempt_id
JOIN target_intent t ON t.intent_id = o.intent_id
JOIN operation_step s ON s.step_id = t.step_id
WHERE s.operation_id = ?
ORDER BY s.ordinal, t.target_ref`)
	rows, err := db.SQL().QueryContext(context.Background(), query, operationID)
	if err != nil {
		t.Fatalf("read the recorded observations: %v", err)
	}
	defer func() { _ = rows.Close() }()

	recorded := make([]recordedObservation, 0, 4)
	for rows.Next() {
		var reading recordedObservation
		if err := rows.Scan(&reading.Source, &reading.Probe, &reading.ObservedState, &reading.SatisfiesSuccess, &reading.EvidenceDigest,
			&reading.AttemptState, &reading.EffectClass, &reading.DesiredState, &reading.TargetProbe, &reading.IntentState); err != nil {
			t.Fatalf("read a recorded observation: %v", err)
		}
		recorded = append(recorded, reading)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read the recorded observations: %v", err)
	}
	return recorded
}

func TestAnOperatorDrivesOneComponentOperationToCompletion(t *testing.T) {
	t.Parallel()

	bothDatabases(t, func(t *testing.T, db *store.DB, dsn string) {
		f := newComponentFixture(t, db)
		token := operatorToken(t, f.fixture)
		hostID := seedComponentHost(t, f, token)

		submitted := submitComponentOperation(t, f, token, hostID, "component-install-1", adapter.OperationInstall)
		if submitted.Status != http.StatusAccepted {
			t.Fatalf("submit = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := submittedOperationID(t, submitted)

		report := runComponentOperation(t, f, token, hostID, operationID)
		if state := stringField(t, report.Body, "state"); state != operationStateCompleted {
			t.Fatalf("operation state = %q, want the operation to complete (%s)", state, report.Raw)
		}
		steps := componentSteps(t, report)
		if len(steps) != 1 {
			t.Fatalf("run reported %d steps, want one per adapter operation", len(steps))
		}
		for _, step := range steps {
			if outcome := stringField(t, step, "outcome"); outcome != effect.OutcomeObserved {
				t.Fatalf("step outcome = %q, want an observation (%v)", outcome, step)
			}
			if probe := stringField(t, step, "probe"); probe != effect.ProbeComponentInstalled {
				t.Fatalf("step probe = %q, want the adapter's own probe", probe)
			}
			if observedState := stringField(t, step, "observed_state"); observedState != effect.StateInstalled {
				t.Fatalf("observed state = %q, want the installed component", observedState)
			}
			if satisfies, _ := step["satisfies"].(bool); !satisfies {
				t.Fatalf("step does not satisfy its probe: %v", step)
			}
			if digest := stringField(t, step, "evidence_digest"); !observation.DigestValid(digest) {
				t.Fatalf("evidence digest = %q, want the adapter's sha256", digest)
			}
		}

		record := readComponentOperation(t, f, token, hostID, operationID)
		recording := object(t, record["operation"])
		if state := stringField(t, recording, "state"); state != operationStateCompleted {
			t.Fatalf("recorded state = %q, want the operation to complete", state)
		}
		intents := componentIntents(t, recording)
		for _, intent := range intents {
			if probe := stringField(t, intent, "probe"); probe != effect.ProbeComponentInstalled {
				t.Fatalf("target intent probe = %q, want the adapter's probe", probe)
			}
			if state := stringField(t, intent, "state"); state != "completed" {
				t.Fatalf("target intent state = %q, want it completed", state)
			}
			readings, ok := intent["observations"].([]any)
			if !ok || len(readings) == 0 {
				t.Fatalf("target intent carries no observation: %v", intent)
			}
			for _, item := range readings {
				reading := object(t, item)
				if satisfies, _ := reading["satisfies_success"].(bool); !satisfies {
					t.Fatalf("recorded observation does not satisfy: %v", reading)
				}
				if observedState := stringField(t, reading, "observed_state"); observedState != effect.StateInstalled {
					t.Fatalf("recorded observation = %q, want the observed component state", observedState)
				}
			}
		}

		rows := componentObservations(t, db, operationID)
		if len(rows) != len(intents) {
			t.Fatalf("recorded %d observations for %d target intents", len(rows), len(intents))
		}
		for _, row := range rows {
			if row.Source != "manager" {
				t.Fatalf("observation source = %q, want the Manager's own adapter run", row.Source)
			}
			if row.AttemptState != "result_received" {
				t.Fatalf("attempt state = %q, want the result recorded", row.AttemptState)
			}
			if row.TargetProbe != row.Probe || row.IntentState != "completed" {
				t.Fatalf("target intent = %+v, want the adapter's observation carried into it", row)
			}
			if !observation.DigestValid(row.EvidenceDigest) {
				t.Fatalf("evidence digest = %q, want the adapter's sha256", row.EvidenceDigest)
			}
			if row.EvidenceDigest != stringField(t, steps[0], "evidence_digest") {
				t.Fatalf("evidence digest = %q, want the digest the adapter reported", row.EvidenceDigest)
			}
			if row.EffectClass != effect.EffectSafelyRetransmittable || row.DesiredState != effect.StateInstalled {
				t.Fatalf("target intent = %+v, want the adapter's declared effect class and desired state", row)
			}
		}
	})
}

func TestAStoppedComponentIsNotReportedHealthy(t *testing.T) {
	t.Parallel()

	bothDatabases(t, func(t *testing.T, db *store.DB, dsn string) {
		f := newComponentFixture(t, db)
		token := operatorToken(t, f.fixture)
		hostID := seedComponentHost(t, f, token)

		submitted := submitComponentOperation(t, f, token, hostID, "component-observe-1", adapter.OperationObserve)
		if submitted.Status != http.StatusAccepted {
			t.Fatalf("submit = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := submittedOperationID(t, submitted)

		report := runComponentOperation(t, f, token, hostID, operationID)
		steps := componentSteps(t, report)
		if observedState := stringField(t, steps[0], "observed_state"); observedState != effect.StateStopped {
			t.Fatalf("observed state = %q, want the stopped component reported", observedState)
		}
		if satisfies, _ := steps[0]["satisfies"].(bool); satisfies {
			t.Fatalf("a stopped role was reported healthy: %v", steps[0])
		}
		if state := stringField(t, report.Body, "state"); state == operationStateCompleted {
			t.Fatalf("operation state = %q, want the stopped role left unresolved", state)
		}

		for _, row := range componentObservations(t, db, operationID) {
			if row.SatisfiesSuccess || row.ObservedState != effect.StateStopped || row.Probe != effect.ProbeComponentServing {
				t.Fatalf("recorded observation = %+v, want the stopped reading carried into the record", row)
			}
		}
	})
}

func TestTheComponentOperationCarriesItsRecoveryPrerequisites(t *testing.T) {
	t.Parallel()

	bothDatabases(t, func(t *testing.T, db *store.DB, dsn string) {
		f := newComponentFixture(t, db)
		token := operatorToken(t, f.fixture)
		hostID := seedComponentHost(t, f, token)

		submitted := submitComponentOperation(t, f, token, hostID, "component-adopt-1", adapter.OperationAdopt)
		if submitted.Status != http.StatusAccepted {
			t.Fatalf("submit = %d (%s)", submitted.Status, submitted.Raw)
		}
		operationID := submittedOperationID(t, submitted)

		record := readComponentOperation(t, f, token, hostID, operationID)
		declared, ok := record["recovery_prerequisites"].([]any)
		if !ok || len(declared) == 0 {
			t.Fatalf("record carries no recovery prerequisites: %v", record)
		}
		codes := make([]string, 0, len(declared))
		for _, item := range declared {
			prerequisite := object(t, item)
			if description := stringField(t, prerequisite, "description"); description == "" {
				t.Fatalf("prerequisite carries no description: %v", prerequisite)
			}
			codes = append(codes, stringField(t, prerequisite, "code"))
		}
		if len(codes) != 2 || codes[0] != "state_dir_retained" || codes[1] != "predecessor_drained" {
			t.Fatalf("recovery prerequisites = %v, want the adapter's declared set", codes)
		}
	})
}

func TestAComponentOperationIsAuthenticatedAndPlaced(t *testing.T) {
	t.Parallel()

	bothDatabases(t, func(t *testing.T, db *store.DB, dsn string) {
		f := newComponentFixture(t, db)
		token := operatorToken(t, f.fixture)
		hostID := seedComponentHost(t, f, token)

		anonymous := f.do(t, newClient(t), http.MethodPost, componentOperationsPath(clusterA, hostID, componentService, componentRole, componentInstance), map[string]any{
			"idempotency_key": "component-anonymous-1",
			"operation":       string(adapter.OperationInstall),
		}, nil)
		requireRefusal(t, anonymous, http.StatusUnauthorized, "unauthorized")

		unplaced := submit(t, f.fixture, token, componentOperationsPath(clusterA, hostID, componentService, componentRole, "syn2"), map[string]any{
			"idempotency_key": "component-unplaced-1",
			"operation":       string(adapter.OperationInstall),
		})
		requireRefusal(t, unplaced, http.StatusPreconditionFailed, "precondition_failed")
	})
}
